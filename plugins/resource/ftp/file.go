package ftp

import (
	"io"
	"io/fs"
	"time"

	client "github.com/jlaffaye/ftp"
)

type entryInfo struct{ client.Entry }

func (e entryInfo) Name() string               { return e.Entry.Name }
func (e entryInfo) Size() int64                { return int64(e.Entry.Size) }
func (e entryInfo) ModTime() time.Time         { return e.Entry.Time }
func (e entryInfo) Sys() any                   { return nil }
func (e entryInfo) IsDir() bool                { return e.Entry.Type == client.EntryTypeFolder }
func (e entryInfo) Type() fs.FileMode          { return e.Mode().Type() }
func (e entryInfo) Info() (fs.FileInfo, error) { return e, nil }
func (e entryInfo) Mode() fs.FileMode {
	switch e.Entry.Type {
	case client.EntryTypeFolder:
		return fs.ModeDir | 0555
	case client.EntryTypeFile:
		return 0444
	default:
		return fs.ModeSymlink
	}
}

type file struct {
	session *session
	info    entryInfo
	body    io.ReadCloser
	pending []entryInfo
	listed  bool
	done    bool
}

func (f *file) Stat() (fs.FileInfo, error) {
	if f.session == nil {
		return nil, fs.ErrClosed
	}
	if err := f.session.ctx.Err(); err != nil {
		return nil, err
	}
	// 数据传输完成后，通过同一控制连接重新取属性，供宿主核对读取前后的内容。
	if f.done && !f.info.IsDir() {
		return f.session.find(f.info.Name())
	}
	return f.info, nil
}

func (f *file) Read(buf []byte) (int, error) {
	if f.session == nil {
		return 0, fs.ErrClosed
	}
	if err := f.session.ctx.Err(); err != nil {
		return 0, err
	}
	if f.info.IsDir() {
		return 0, fs.ErrInvalid
	}
	if len(buf) == 0 {
		return 0, nil
	}
	if f.done {
		return 0, io.EOF
	}
	if f.body == nil {
		var err error
		f.body, err = f.session.read(f.info.Name())
		if err != nil {
			return 0, err
		}
	}
	n, err := f.body.Read(buf)
	if err == io.EOF {
		closeErr := f.body.Close()
		f.body, f.done = nil, true
		if closeErr != nil {
			return n, f.session.failed("transfer")
		}
	} else if err != nil {
		return n, f.session.failed("read")
	}
	return n, err
}

func (f *file) ReadDir(n int) ([]fs.DirEntry, error) {
	if f.session == nil {
		return nil, fs.ErrClosed
	}
	if err := f.session.ctx.Err(); err != nil {
		return nil, err
	}
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	if !f.listed {
		var err error
		f.pending, err = f.session.list()
		if err != nil {
			return nil, err
		}
		f.listed = true
	}
	count := len(f.pending)
	if n > 0 {
		if count == 0 {
			return nil, io.EOF
		}
		count = min(n, count)
	}
	items := make([]fs.DirEntry, count)
	for i := range items {
		items[i] = f.pending[i]
	}
	f.pending = f.pending[count:]
	return items, nil
}

func (f *file) Close() error {
	if f.session == nil {
		return nil
	}
	var err error
	if f.body != nil {
		if f.body.Close() != nil {
			err = f.session.failed("transfer")
		}
	}
	f.session.close()
	f.session, f.body, f.pending = nil, nil, nil
	return err
}
