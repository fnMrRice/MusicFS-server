package sourceaccess

import (
	"context"
	"fmt"
	"os"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
)

// 本机原生句柄由本地读取插件从部署边界逐级打开。远端位置禁止回退到本机文件系统。
func openConfiguredRoot(cfg RootConfig) (*os.Root, error) {
	if cfg.Remote() {
		return nil, fmt.Errorf("UNSUPPORTED: this operation requires a local file root")
	}
	if cfg.OpenLocal != nil {
		return cfg.OpenLocal()
	}
	if cfg.Location.Protocol == "file" {
		return local.OpenWithin(cfg.Location.Root, cfg.Boundary, cfg.Path)
	}
	return local.OpenRoot(cfg.Boundary, cfg.Path)
}

func openSourceFile(cfg RootConfig, root *os.Root, name string) (*os.File, error) {
	if cfg.OpenLocal == nil {
		return root.Open(name)
	}
	file, _, err := local.OpenReadFile(root, name)
	return file, err
}

// CheckRootAccess 在复用索引或快照时重新核验本地文件插件的当前授权。
func (a *Access) CheckRootAccess(id string) error {
	cfg, ok := a.roots[id]
	if !ok {
		return fmt.Errorf("ACCESS_DENIED: unknown root")
	}
	if cfg.OpenLocal == nil {
		return nil
	}
	return a.checkRootIdentity(id)
}

func (a *Access) checkRootIdentity(id string) error {
	root, err := a.openRoot(id)
	if err != nil {
		return err
	}
	return root.Close()
}

func configuredIdentity(ctx context.Context, cfg RootConfig) (string, error) {
	if cfg.Remote() {
		root, identity, err := openRemoteRoot(ctx, cfg)
		if err == nil {
			root.Close()
		}
		return identity, err
	}
	root, err := openConfiguredRoot(cfg)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer f.Close()
	return fileIdentity(f)
}
