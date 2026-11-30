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
	if cfg.Location.Protocol == "file" {
		return local.OpenWithin(cfg.Location.Root, cfg.Boundary, cfg.Path)
	}
	return local.OpenRoot(cfg.Boundary, cfg.Path)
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
