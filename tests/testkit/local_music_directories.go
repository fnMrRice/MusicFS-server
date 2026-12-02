package testkit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"go.yaml.in/yaml/v3"
)

// SetLocalMusicDirectories 将测试授权写入本地读取插件实际使用的配置文件。
func SetLocalMusicDirectories(t testing.TB, dataRoot string, read, write map[string]string) {
	t.Helper()
	roots := func(paths map[string]string) []pluginproto.DirectoryRoot {
		directories := make([]pluginproto.DirectoryRoot, 0, len(paths))
		for id, path := range paths {
			directories = append(directories, pluginproto.DirectoryRoot{ID: id, Path: path})
		}
		slices.SortFunc(directories, func(a, b pluginproto.DirectoryRoot) int { return strings.Compare(a.ID, b.ID) })
		return directories
	}
	configDir := filepath.Join(dataRoot, "plugin-config")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	body, err := yaml.Marshal(map[string]any{"preference": map[string]any{"readRoots": roots(read), "writeRoots": roots(write)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, local.PluginID+".yaml"), body, 0600); err != nil {
		t.Fatal(err)
	}
}
