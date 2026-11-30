package nas

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/buildbarn/go-xdr/pkg/protocols/nfsv3"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type nfsInfo struct {
	name string
	attr nfsv3.Fattr3
}

func (i nfsInfo) Name() string { return i.name }
func (i nfsInfo) Sys() any     { return nil }
func (i nfsInfo) Size() int64  { return int64(i.attr.Size) }
func (i nfsInfo) IsDir() bool  { return i.attr.Type == nfsv3.NF3DIR }
func (i nfsInfo) ModTime() time.Time {
	return time.Unix(int64(i.attr.Mtime.Seconds), int64(i.attr.Mtime.Nseconds))
}
func (i nfsInfo) FileIdentity() string { return fmt.Sprintf("%x:%x", i.attr.Fsid, i.attr.Fileid) }
func (i nfsInfo) Mode() fs.FileMode {
	mode := fs.FileMode(i.attr.Mode & 0777)
	switch i.attr.Type {
	case nfsv3.NF3REG:
		return mode
	case nfsv3.NF3DIR:
		return mode | fs.ModeDir
	case nfsv3.NF3LNK:
		return mode | fs.ModeSymlink
	default:
		return mode | fs.ModeIrregular
	}
}

type nfsFile struct {
	root     *nfsRoot
	fh       nfsv3.NfsFh3
	info     nfsInfo
	closed   atomic.Bool
	mu       sync.Mutex
	offset   int64
	cookie   uint64
	verifier [8]byte
	pending  []fs.DirEntry
	listed   int
	cursors  map[uint64]bool
	eof      bool
}

const nfsDirectoryPageBytes = 16384

func (f *nfsFile) active() error {
	if f.closed.Load() || f.root.closed.Load() {
		return fs.ErrClosed
	}
	return f.root.client.ctx.Err()
}

func (f *nfsFile) Close() error {
	f.closed.Store(true)
	return nil
}

func (f *nfsFile) Stat() (fs.FileInfo, error) {
	if err := f.active(); err != nil {
		return nil, err
	}
	attr, err := f.root.getattr(f.fh)
	if err != nil {
		return nil, err
	}
	if attr.Size > math.MaxInt64 {
		return nil, errors.New("NFS file size exceeds limit")
	}
	return nfsInfo{name: f.info.name, attr: attr}, nil
}

func (f *nfsFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.readChunk(p, f.offset)
	f.offset += int64(n)
	return n, err
}

// NFS 的 READ 可以短读。ReaderAt 在本次调用中填满所需范围或返回错误。
func (f *nfsFile) ReadAt(p []byte, off int64) (int, error) {
	if err := f.active(); err != nil {
		return 0, err
	}
	if off < 0 || int64(len(p)) > math.MaxInt64-off {
		return 0, fs.ErrInvalid
	}
	total := 0
	for total < len(p) {
		n, err := f.readChunk(p[total:], off+int64(total))
		total += n
		if err != nil {
			if err == io.EOF && total == len(p) {
				err = nil
			}
			return total, err
		}
	}
	return total, nil
}

func (f *nfsFile) readChunk(p []byte, off int64) (int, error) {
	if err := f.active(); err != nil {
		return 0, err
	}
	if off < 0 || !f.info.Mode().IsRegular() {
		return 0, fs.ErrInvalid
	}
	if len(p) == 0 {
		return 0, nil
	}
	count := uint32(min(len(p), int(f.root.readSize)))
	result, err := nfsCall(f.root.client, 6, &nfsv3.Read3args{File: f.fh, Offset: uint64(off), Count: count}, nfsv3.ReadRead3res)
	if err != nil {
		return 0, err
	}
	chunk := result.(*nfsv3.Read3res_NFS3_OK).Resok
	if chunk.Count > count || int(chunk.Count) != len(chunk.Data) || chunk.Count == 0 && !chunk.Eof {
		return 0, errors.New("invalid NFS read response")
	}
	n := copy(p, chunk.Data)
	if chunk.Eof {
		return n, io.EOF
	}
	return n, nil
}

func (f *nfsFile) ReadDir(n int) ([]fs.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.active(); err != nil {
		return nil, err
	}
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	var entries []fs.DirEntry
	for n <= 0 || len(entries) < n {
		if len(f.pending) == 0 {
			if f.eof {
				if n > 0 && len(entries) == 0 {
					return nil, io.EOF
				}
				break
			}
			if err := f.nextPage(); err != nil {
				return entries, err
			}
		}
		count := len(f.pending)
		if n > 0 {
			count = min(count, n-len(entries))
		}
		entries = append(entries, f.pending[:count]...)
		f.pending = f.pending[count:]
	}
	return entries, nil
}

func (f *nfsFile) nextPage() error {
	args := nfsv3.Readdir3args{Dir: f.fh, Cookie: f.cookie, Cookieverf: f.verifier, Count: nfsDirectoryPageBytes}
	result, err := nfsCall(f.root.client, 16, &args, nfsv3.ReadReaddir3res)
	if err != nil {
		return err
	}
	page := result.(*nfsv3.Readdir3res_NFS3_OK).Resok
	if f.cookie != 0 && page.Cookieverf != f.verifier {
		return errors.New("RESOURCE_CHANGED: NFS directory verifier changed")
	}
	var entries []fs.DirEntry
	cookie := f.cookie
	for item := page.Reply.Entries; item != nil; item = item.Nextentry {
		cookie = item.Cookie
		f.listed++
		if f.listed > 50002 {
			return errors.New("NFS directory entry limit exceeded")
		}
		if item.Name == "." || item.Name == ".." {
			continue
		}
		if len(item.Name) > 4096 || !resource.ValidPath(item.Name) || strings.Contains(item.Name, "/") {
			return errors.New("invalid NFS directory entry")
		}
		_, attr, err := f.root.lookup(f.fh, item.Name)
		if err != nil {
			return err
		}
		info := nfsInfo{name: item.Name, attr: attr}
		entries = append(entries, fs.FileInfoToDirEntry(info))
	}
	if !page.Reply.Eof {
		if cookie == 0 || f.cursors[cookie] {
			return errors.New("NFS directory cursor did not progress")
		}
		if f.cursors == nil {
			f.cursors = make(map[uint64]bool)
		}
		f.cursors[cookie] = true
	}
	f.cookie, f.verifier, f.pending, f.eof = cookie, page.Cookieverf, entries, page.Reply.Eof
	return nil
}
