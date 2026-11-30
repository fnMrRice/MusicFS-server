package nas

import (
	"errors"
	"io"
	"io/fs"
	"math"
	"strings"
	"time"

	"github.com/jfjallid/go-smb/smb"
)

type smbInfo struct {
	name     string
	size     uint64
	modified uint64
	attrs    uint32
}

func (i smbInfo) Name() string { return i.name }
func (i smbInfo) Size() int64  { return int64(i.size) }
func (i smbInfo) Sys() any     { return nil }
func (i smbInfo) IsDir() bool  { return i.Mode().IsDir() }
func (i smbInfo) Hidden() bool { return i.attrs&smb.FileAttrHidden != 0 }
func (i smbInfo) Mode() fs.FileMode {
	switch {
	case i.attrs&smb.FileAttrReparsePoint != 0:
		return fs.ModeSymlink
	case i.attrs&smb.FileAttrDirectory != 0:
		return fs.ModeDir | 0555
	default:
		return 0444
	}
}

func (i smbInfo) ModTime() time.Time {
	const ticksPerSecond = 10_000_000
	const unixEpoch = 11_644_473_600
	return time.Unix(int64(i.modified/ticksPerSecond)-unixEpoch, int64(i.modified%ticksPerSecond)*100)
}

type smbFile struct {
	root    *smbRoot
	remote  *smb.File
	info    smbInfo
	offset  int64
	pending []fs.DirEntry
	eof     bool
}

func (f *smbFile) Stat() (fs.FileInfo, error) {
	if f.remote == nil {
		return nil, fs.ErrClosed
	}
	return f.info, nil
}

func (f *smbFile) Read(buf []byte) (int, error) {
	if f.remote == nil {
		return 0, fs.ErrClosed
	}
	if f.info.IsDir() {
		return 0, fs.ErrInvalid
	}
	if len(buf) == 0 {
		return 0, nil
	}
	timeout := f.root.timeout()
	defer timeout.Stop()
	n, err := f.remote.ReadFileContext(f.root.ctx, buf, uint64(f.offset))
	f.offset += int64(n)
	return n, err
}

func (f *smbFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if f.remote == nil {
		return nil, fs.ErrClosed
	}
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	timeout := f.root.timeout()
	defer timeout.Stop()
	entries := []fs.DirEntry{}
	for n <= 0 || len(entries) < n {
		if len(f.pending) == 0 {
			if f.eof {
				if n > 0 && len(entries) == 0 {
					return entries, io.EOF
				}
				break
			}
			page, err := f.remote.QueryDirectoryContext(f.root.ctx, "*", 0, 0, 65536)
			if err != nil {
				return entries, err
			}
			f.eof = len(page) == 0
			for _, item := range page {
				if item.Name == "." || strings.Contains(item.Name, "/") || !smbPath(item.Name) || item.Size > math.MaxInt64 {
					return entries, errors.New("invalid SMB directory entry")
				}
				info := smbInfo{name: item.Name, size: item.Size, modified: item.LastWriteTime}
				if item.IsDir {
					info.attrs |= smb.FileAttrDirectory
				}
				if item.IsJunction {
					info.attrs |= smb.FileAttrReparsePoint
				}
				if item.IsHidden {
					info.attrs |= smb.FileAttrHidden
				}
				f.pending = append(f.pending, fs.FileInfoToDirEntry(info))
			}
		}
		count := len(f.pending)
		if n > 0 {
			count = min(count, n-len(entries))
		}
		if len(entries)+count > 50000 {
			return nil, errors.New("SMB directory entry limit exceeded")
		}
		entries = append(entries, f.pending[:count]...)
		f.pending = f.pending[count:]
	}
	return entries, nil
}

func (f *smbFile) Close() error {
	if f.remote == nil {
		return nil
	}
	timeout := f.root.timeout()
	defer timeout.Stop()
	err := f.remote.CloseFile()
	f.remote = nil
	return err
}
