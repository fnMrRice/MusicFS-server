package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

const PluginID = "musicfs.resource.local"

// FileScope 在调用时固定允许的目录，OnlyFile 用于只读的实例配置文件。
type FileScope struct{ Directory, OnlyFile string }

// FileService 按受信宿主绑定的调用方身份选择根，插件不能自行提供主机路径。
type FileService struct {
	Scopes  func(context.Context) map[string][]string
	Resolve func(context.Context, string, bool) (FileScope, error)
}

func denied() error {
	return pluginproto.Failure("ACCESS_DENIED", "File access is outside the granted scope")
}

// 从卷根逐级核对目录句柄与当前目录项的身份，配置路径中的符号链接不能改变授权目标。
func openCheckedDir(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, denied()
	}
	volumeRoot := filepath.VolumeName(path) + string(filepath.Separator)
	r, err := os.OpenRoot(volumeRoot)
	if err != nil {
		return nil, denied()
	}
	rel, err := filepath.Rel(volumeRoot, path)
	if err != nil {
		r.Close()
		return nil, denied()
	}
	if rel == "." {
		return r, nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		child, err := r.OpenRoot(part)
		if err != nil {
			r.Close()
			return nil, denied()
		}
		entry, e1 := r.Lstat(part)
		opened, e2 := child.Stat(".")
		r.Close()
		if e1 != nil || e2 != nil || !entry.IsDir() || entry.Mode()&os.ModeSymlink != 0 || !os.SameFile(entry, opened) {
			child.Close()
			return nil, denied()
		}
		r = child
	}
	return r, nil
}

func (s FileService) scoped(ctx context.Context, request pluginproto.FileRequest, method string) (*os.Root, string, error) {
	if s.Resolve == nil || request.RootID == "" || !fs.ValidPath(request.Path) || strings.ContainsAny(request.Path, "\\:\x00") || len(request.Path) > 4096 {
		return nil, "", denied()
	}
	if request.Path == "." && method != "host.file.list" {
		return nil, "", denied()
	}
	name, err := filepath.Localize(request.Path)
	if err != nil {
		return nil, "", denied()
	}
	scope, err := s.Resolve(ctx, request.RootID, method == "host.file.write")
	if err != nil {
		return nil, "", err
	}
	if scope.OnlyFile != "" && (method != "host.file.read" || request.Path != scope.OnlyFile) {
		return nil, "", denied()
	}
	root, err := openCheckedDir(scope.Directory)
	return root, name, err
}

// OpenReadFile 在已授权根中打开普通文件，核对目录项与句柄身份。流式调用方可自行限制读取大小。
func OpenReadFile(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, denied()
	}
	file, err := openFileForRead(root, name)
	if err != nil {
		return nil, nil, err
	}
	current, err := file.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		file.Close()
		return nil, nil, denied()
	}
	return file, current, nil
}

func (s FileService) Handle(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch method {
	case "host.file.read":
		var q pluginproto.FileRequest
		if pluginproto.DecodeOnline(raw, &q) != nil {
			return nil, denied()
		}
		root, name, err := s.scoped(ctx, q, method)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		file, current, err := OpenReadFile(root, name)
		if err != nil {
			return nil, denied()
		}
		defer file.Close()
		if current.Size() > pluginproto.MaxFileBytes {
			return nil, denied()
		}
		data, err := io.ReadAll(io.LimitReader(file, pluginproto.MaxFileBytes+1))
		if err != nil || len(data) > pluginproto.MaxFileBytes {
			return nil, denied()
		}
		return pluginproto.FileData{Data: data}, ctx.Err()
	case "host.file.write":
		var q pluginproto.FileWriteRequest
		if len(raw) > 2*pluginproto.MaxFileBytes || pluginproto.DecodeOnline(raw, &q) != nil || q.Data == nil || len(q.Data) > pluginproto.MaxFileBytes {
			return nil, denied()
		}
		root, name, err := s.scoped(ctx, q.FileRequest, method)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if err := writeAtomic(ctx, root, name, q.Data); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	case "host.file.list":
		var q pluginproto.FileListRequest
		if pluginproto.DecodeOnline(raw, &q) != nil || q.Offset < 0 || q.Offset > 8192 || q.Limit < 1 || q.Limit > 256 {
			return nil, denied()
		}
		root, name, err := s.scoped(ctx, q.FileRequest, method)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		dirRoot, err := root.OpenRoot(name)
		if err != nil {
			return nil, denied()
		}
		defer dirRoot.Close()
		dir, err := dirRoot.Open(".")
		if err != nil {
			return nil, denied()
		}
		defer dir.Close()
		names, err := dir.Readdirnames(q.Offset + q.Limit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, denied()
		}
		names = names[min(q.Offset, len(names)):]
		page := pluginproto.FilePage{Names: append([]string{}, names[:min(q.Limit, len(names))]...)}
		if len(names) > q.Limit && q.Offset+q.Limit <= 8192 {
			next := q.Offset + q.Limit
			page.Next = &next
		}
		return page, ctx.Err()
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "Unknown file operation")
	}
}

func writeAtomic(ctx context.Context, root *os.Root, name string, data []byte) error {
	dir, err := root.OpenRoot(filepath.Dir(name))
	if err != nil {
		return denied()
	}
	defer dir.Close()
	name = filepath.Base(name)
	if i, err := dir.Lstat(name); err == nil && !i.Mode().IsRegular() || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return denied()
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return denied()
	}
	tmp := ".musicfs-write-" + hex.EncodeToString(token[:])
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return denied()
	}
	defer dir.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return denied()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dir.Rename(tmp, name); err != nil {
		return denied()
	}
	return nil
}
