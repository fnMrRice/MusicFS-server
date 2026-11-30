package webdav

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	dav "github.com/emersion/go-webdav"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type fileInfo struct{ info *dav.FileInfo }

func (i fileInfo) Name() string       { return path.Base(i.info.Path) }
func (i fileInfo) Size() int64        { return i.info.Size }
func (i fileInfo) ModTime() time.Time { return i.info.ModTime }
func (i fileInfo) IsDir() bool        { return i.info.IsDir }
func (i fileInfo) Sys() any           { return nil }
func (i fileInfo) Mode() fs.FileMode {
	if i.info.IsDir {
		return fs.ModeDir | 0555
	}
	return 0444
}

type file struct {
	ctx     context.Context
	cancel  context.CancelFunc
	root    *root
	path    string
	dir     bool
	mu      sync.Mutex
	body    io.ReadCloser
	entries []fs.DirEntry
	listed  bool
}

func (f *file) Stat() (fs.FileInfo, error) {
	fi, err := f.root.stat(f.ctx, f.path)
	if err != nil {
		return nil, err
	}
	return fi, nil
}

func (f *file) Close() error {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.body == nil {
		return nil
	}
	err := f.body.Close()
	f.body = nil
	return err
}

func (f *file) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	if f.dir {
		return 0, fs.ErrInvalid
	}
	if f.body == nil {
		body, err := f.root.client.Open(f.ctx, f.path)
		if err != nil {
			return 0, err
		}
		f.body = body
	}
	return f.body.Read(p)
}

func (f *file) ReadDir(n int) ([]fs.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	if !f.dir {
		return nil, fs.ErrInvalid
	}
	if !f.listed {
		entries, err := f.listChildren()
		if err != nil {
			return nil, err
		}
		f.entries, f.listed = entries, true
	}
	count := len(f.entries)
	if n > 0 {
		if count == 0 {
			return nil, io.EOF
		}
		count = min(count, n)
	}
	batch := f.entries[:count]
	f.entries = f.entries[count:]
	return batch, nil
}

func (f *file) listChildren() ([]fs.DirEntry, error) {
	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	items, err := f.root.client.ReadDir(ctx, strings.TrimSuffix(f.path, "/")+"/", false)
	if err != nil {
		return nil, err
	}
	if len(items) > 50001 {
		return nil, errors.New("WebDAV directory entry limit exceeded")
	}
	entries := make([]fs.DirEntry, 0, len(items))
	for idx := range items {
		item := &items[idx]
		name := canonicalHref(item.Path)
		if name == f.path && item.IsDir {
			continue
		}
		// 只接受请求集合的直接子项。子项的 href 不会作为下一次请求的地址。
		base := path.Base(name)
		if path.Dir(name) != f.path || name != path.Join(f.path, base) || base == "." || !resource.ValidPath(base) || item.Size < 0 {
			return nil, fs.ErrInvalid
		}
		entries = append(entries, fs.FileInfoToDirEntry(fileInfo{item}))
	}
	// 多状态响应没有规定顺序，同一目录跨请求分页时保持一致。
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for idx := 1; idx < len(entries); idx++ {
		if entries[idx-1].Name() == entries[idx].Name() {
			return nil, fs.ErrInvalid
		}
	}
	return entries, nil
}
