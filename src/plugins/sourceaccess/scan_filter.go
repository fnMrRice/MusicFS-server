package sourceaccess

import (
	"errors"
	"io/fs"
	"os"
	"path"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func excludedEntry(root *os.Root, scope pluginproto.ScanScope, relative string, info fs.FileInfo) (bool, error) {
	return excludedByPolicy(root.Lstat, scope, relative, info)
}

func excludedByPolicy(stat func(string) (fs.FileInfo, error), scope pluginproto.ScanScope, relative string, info fs.FileInfo) (bool, error) {
	return excludedAt(stat, scope, relative, relative, info)
}

func hasHiddenAttribute(info fs.FileInfo) bool {
	remote, ok := info.(interface{ Hidden() bool })
	return hiddenAttribute(info) || ok && remote.Hidden()
}

// logical 是相对授权根的路径，name 是相对当前目录句柄的路径。
func excludedAt(stat func(string) (fs.FileInfo, error), scope pluginproto.ScanScope, logical, name string, info fs.FileInfo) (bool, error) {
	if scope.SkipHidden && logical != "." && (pluginproto.HasHiddenPathSegment(logical) || hasHiddenAttribute(info)) {
		return true, nil
	}
	if !scope.RespectNoMedia || !info.IsDir() {
		return false, nil
	}
	// Lstat tests marker existence without opening it or following a symlink.
	_, err := stat(path.Join(name, ".nomedia"))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}
