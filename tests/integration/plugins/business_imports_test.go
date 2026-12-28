package plugins_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 业务层只能直接引用宿主接口和 SDK。扫描全部构建目标，避免平台专用文件绕开约束。
func TestBusinessPackagesDoNotImportConcretePlugins(t *testing.T) {
	const prefix = "github.com/fnMrRice/MusicFS-server/plugins/"
	for _, name := range []string{"app/api", "library", "metadata", "playback"} {
		root := filepath.Join("..", "..", "..", "src", name)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range file.Imports {
				value, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				if strings.HasPrefix(value, prefix) {
					t.Errorf("%s imports concrete plugin %s", path, value)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
