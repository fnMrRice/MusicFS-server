// Package local 使用操作系统的目录句柄读取授权子树。
package local

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: PluginID, Name: "本地文件读取", Protocols: []string{"file"}}
}

func (Plugin) ValidateLocation(loc resource.Location) error {
	if loc.Protocol != "file" || !filepath.IsAbs(loc.Root) || loc.Host != "" || loc.Port != 0 || loc.Username != "" ||
		loc.PasswordEnv != "" || loc.Domain != "" || loc.UID != 0 || loc.GID != 0 {
		return fs.ErrInvalid
	}
	return nil
}

type rootFS struct {
	fs.FS
	root *os.Root
}

func (r rootFS) Close() error { return r.root.Close() }

// OpenRoot 从部署边界打开目录，保留 os.Root 供本机文件身份和稳定读保护使用。
func OpenRoot(boundary, path string) (*os.Root, error) {
	if boundary == "" {
		boundary = path
	}
	if !filepath.IsAbs(boundary) {
		return nil, fs.ErrPermission
	}
	root, err := os.OpenRoot(boundary)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return descend(root, boundary, path)
}

func descend(root *os.Root, parent, target string) (*os.Root, error) {
	rel, err := filepath.Rel(parent, target)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return nil, fs.ErrPermission
	}
	return root.OpenRoot(rel)
}

// OpenWithin 依次限定部署位置、实例授权及所选子树，防止中间链接越界。
func OpenWithin(location, boundary, path string) (*os.Root, error) {
	root, err := OpenRoot(location, boundary)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return descend(root, boundary, path)
}

// OpenReadDirectory 使用与文件服务相同的目录句柄检查，把读取权限限定在所选子树。
func OpenReadDirectory(directory, subdirectory string) (*os.Root, error) {
	if !resource.ValidPath(subdirectory) {
		return nil, denied()
	}
	name, err := filepath.Localize(subdirectory)
	if err != nil {
		return nil, denied()
	}
	root, err := openCheckedDir(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.OpenRoot(name)
}

// OpenWriteDirectory 从卷根逐级固定实际写入目录，拒绝授权根及子目录中的链接。
func OpenWriteDirectory(directory, target string) (*os.Root, error) {
	rel, err := filepath.Rel(directory, target)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return nil, denied()
	}
	return openCheckedDir(target)
}

func (p Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.ValidateLocation(loc) != nil || !resource.ValidPath(subdir) {
		return nil, fs.ErrInvalid
	}
	relative, err := filepath.Localize(subdir)
	if err != nil {
		return nil, err
	}
	r, err := OpenRoot(loc.Root, filepath.Join(loc.Root, relative))
	if err != nil {
		return nil, err
	}
	return rootFS{FS: r.FS(), root: r}, nil
}
