package backup

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	sqliteoptions "github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

type stateExclusions struct {
	files   map[string]os.FileInfo
	options map[string]map[string]string
}

// 停机备份也会遍历未选后端可能存放过数据的目录。按路径和文件身份排除库、日志和凭据。
func databaseExclusions(c config.Config) (stateExclusions, error) {
	e := stateExclusions{files: map[string]os.FileInfo{}, options: map[string]map[string]string{}}
	inspected := map[string]bool{}
	add := func(backend string, options map[string]string) error {
		paths, err := c.DatabaseFiles(backend, options)
		if err != nil {
			return err
		}
		if backend == "sqlite" {
			main, _, err := sqliteoptions.Paths(c.DataRoot, options)
			if err != nil {
				return err
			}
			if !inspected[main] {
				snapshots, err := migrationSnapshots(main)
				if err != nil {
					return err
				}
				paths = append(paths, snapshots...)
				inspected[main] = true
			}
		}
		for _, name := range paths {
			key := pathKey(name)
			if _, ok := e.files[key]; ok {
				continue
			}
			info, err := os.Stat(name)
			if err != nil && !os.IsNotExist(err) {
				return domain.Fail("INVALID_ARGUMENT", "Cannot identify protected database files for backup")
			}
			e.files[key] = info
		}
		return nil
	}
	// 配置指向新位置时，旧版默认路径仍可能有残留数据库。
	if err := add("sqlite", nil); err != nil {
		return e, err
	}
	for _, backend := range []string{"sqlite", "postgres"} {
		values, err := c.DatabaseOptions(backend)
		if err != nil {
			return e, err
		}
		e.options[backend] = values
		if err := add(backend, values); err != nil {
			return e, err
		}
	}
	if c.Storage.Backend == "postgres" || c.Storage.Backend == "sqlite" {
		if err := add(c.Storage.Backend, c.Storage.Options); err != nil {
			return e, err
		}
	}
	return e, nil
}

// SQLite 升级会在主库旁生成 <文件名>.before-NNN；这些文件或其硬链接不能作为普通状态收进包。
func migrationSnapshots(main string) ([]string, error) {
	dir := filepath.Dir(main)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := pathKey(filepath.Base(main) + ".before-")
	var paths []string
	for _, entry := range entries {
		if strings.HasPrefix(pathKey(entry.Name()), prefix) {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	return paths, nil
}

func (e stateExclusions) matchesPath(name string) bool {
	_, exists := e.files[pathKey(name)]
	return exists
}

func pathKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(name)
	}
	return name
}

func (e stateExclusions) matchesFile(info os.FileInfo) bool {
	for _, protected := range e.files {
		if protected != nil && os.SameFile(protected, info) {
			return true
		}
	}
	return false
}

func (e stateExclusions) checkConfiguration(c config.Config) error {
	for backend, old := range e.options {
		values, err := c.DatabaseOptions(backend)
		if err != nil || !maps.Equal(old, values) {
			return domain.Fail("RESOURCE_CHANGED", "Database configuration changed during backup")
		}
	}
	return nil
}
