package sourceaccess

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type listDirectory struct {
	files fs.FS
	stat  func(string) (fs.FileInfo, error)
	close func() error
}

// ListResources 在扫描授权下列出直接子项。列表可以包含非音频文件，不产生扫描发布凭据。
func (a *Access) ListResources(ctx context.Context, scope pluginproto.ScanScope, dir, kind string, offset, limit int) (resource.Page, error) {
	cfg, ok := a.roots[scope.RootID]
	if !ok || cfg.ExpectedIdentity != scope.RootIdentity || !resource.ValidPath(dir) || !scope.ContainsDirectory(dir) {
		return resource.Page{}, pluginproto.Failure("ACCESS_DENIED", "Directory is outside the scan scope")
	}
	tree, err := a.openListDirectory(ctx, cfg, scope, dir)
	if err != nil {
		return resource.Page{}, err
	}
	defer tree.close()
	page, err := resource.List(ctx, tree.files, ".", kind, offset, limit)
	if err != nil {
		if errors.Is(err, fs.ErrInvalid) {
			return resource.Page{}, pluginproto.Failure("INVALID_ARGUMENT", "Invalid directory listing or page")
		}
		return resource.Page{}, listUnavailable(ctx)
	}
	visible := page.Entries[:0]
	for _, entry := range page.Entries {
		child := path.Join(dir, entry.Name)
		if entry.Kind == "directory" && !scope.ContainsDirectory(child) || entry.Kind == "file" && !scope.Contains(scope.RootID, child) {
			continue
		}
		info, err := tree.stat(entry.Name)
		if err != nil {
			return resource.Page{}, listUnavailable(ctx)
		}
		if info.Mode()&fs.ModeSymlink != 0 || info.IsDir() != (entry.Kind == "directory") || !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		skip, err := excludedAt(tree.stat, scope, child, entry.Name, info)
		if err != nil {
			return resource.Page{}, listUnavailable(ctx)
		}
		if !skip {
			visible = append(visible, entry)
		}
	}
	page.Entries = visible
	if err := ctx.Err(); err != nil {
		return resource.Page{}, err
	}
	return page, nil
}

func listUnavailable(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return pluginproto.Failure("SOURCE_OFFLINE", "Cannot verify resource directory")
}

func checkListDirectory(ctx context.Context, scope pluginproto.ScanScope, logical, name string, stat func(string) (fs.FileInfo, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := stat(name)
	if err != nil {
		return listUnavailable(ctx)
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return pluginproto.Failure("ACCESS_DENIED", "Directory is not accessible under the scan grant")
	}
	skip, err := excludedAt(stat, scope, logical, name, info)
	if err != nil {
		return listUnavailable(ctx)
	}
	if skip {
		return pluginproto.Failure("ACCESS_DENIED", "Directory is excluded by the scan policy")
	}
	return nil
}

func (a *Access) openListDirectory(ctx context.Context, cfg RootConfig, scope pluginproto.ScanScope, dir string) (listDirectory, error) {
	if cfg.Remote() {
		root, _, err := openRemoteRoot(ctx, cfg)
		if err != nil {
			return listDirectory{}, listUnavailable(ctx)
		}
		// NAS 插件从绑定的共享或导出根解析路径并拒绝链接。
		stat := func(name string) (fs.FileInfo, error) { return fs.Stat(root, name) }
		prefix := "."
		if dir != "." {
			for part := range strings.SplitSeq(dir, "/") {
				if err := checkListDirectory(ctx, scope, prefix, prefix, stat); err != nil {
					root.Close()
					return listDirectory{}, err
				}
				prefix = path.Join(prefix, part)
			}
		}
		if err = checkListDirectory(ctx, scope, dir, dir, stat); err != nil {
			root.Close()
			return listDirectory{}, err
		}
		subtree, err := fs.Sub(root, dir)
		if err != nil {
			root.Close()
			return listDirectory{}, listUnavailable(ctx)
		}
		return listDirectory{files: subtree, stat: func(p string) (fs.FileInfo, error) { return fs.Stat(subtree, p) }, close: root.Close}, nil
	}
	root, err := a.openRoot(cfg.ID)
	if err != nil {
		return listDirectory{}, listUnavailable(ctx)
	}
	// 每一级打开后与该级的目录条目核对身份，再从固定句柄检查隐藏属性与 .nomedia。
	logical := "."
	if err = checkListDirectory(ctx, scope, logical, ".", root.Lstat); err != nil {
		root.Close()
		return listDirectory{}, err
	}
	if dir != "." {
		for part := range strings.SplitSeq(dir, "/") {
			before, err := root.Lstat(part)
			if err != nil || !before.IsDir() || before.Mode()&fs.ModeSymlink != 0 {
				root.Close()
				return listDirectory{}, pluginproto.Failure("ACCESS_DENIED", "Directory is not accessible under the scan grant")
			}
			child, err := root.OpenRoot(part)
			root.Close()
			if err != nil {
				return listDirectory{}, listUnavailable(ctx)
			}
			root = child
			after, err := root.Stat(".")
			if err != nil || !os.SameFile(before, after) {
				root.Close()
				return listDirectory{}, pluginproto.Failure("RESOURCE_CHANGED", "Resource directory changed")
			}
			logical = path.Join(logical, part)
			if err := checkListDirectory(ctx, scope, logical, ".", root.Lstat); err != nil {
				root.Close()
				return listDirectory{}, err
			}
		}
	}
	return listDirectory{files: root.FS(), stat: root.Lstat, close: root.Close}, nil
}
