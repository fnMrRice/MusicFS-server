package options

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// LockSuffix 指定运行与离线维护持有的进程锁；配置写锁单独使用 .lock。
const LockSuffix = ".musicfs.lock"

// Paths 解析两份数据库的实际路径，拒绝相互覆盖数据库、日志或迁移备份的配置。
func Paths(dataRoot string, values map[string]string) (string, string, error) {
	if !filepath.IsAbs(dataRoot) {
		return "", "", errors.New("SQLite data root must be absolute")
	}
	for key := range values {
		if key != "path" && key != "statePath" {
			return "", "", errors.New("unknown SQLite storage option")
		}
	}
	main, err := databasePath(dataRoot, values, "path", DefaultPath)
	if err != nil {
		return "", "", err
	}
	state, err := databasePath(dataRoot, values, "statePath", DefaultStatePath)
	if err != nil {
		return "", "", err
	}
	if overlapsDatabase(main, state) || overlapsDatabase(state, main) {
		return "", "", errors.New("SQLite library and state database paths overlap")
	}
	return main, state, nil
}

func databasePath(root string, values map[string]string, key, fallback string) (string, error) {
	path, ok := values[key]
	if !ok {
		path = fallback
	}
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) || len(path) > 4096 {
		return "", errors.New("invalid SQLite database file path")
	}
	if !filepath.IsAbs(path) {
		if filepath.VolumeName(path) != "" || os.IsPathSeparator(path[0]) {
			return "", errors.New("ambiguous SQLite database file path")
		}
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	// 支持尚未创建的目录，同时统一已有目录与链接的真实位置。
	current := path
	for {
		info, err := os.Lstat(current)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				info, err = os.Stat(resolved)
				if err != nil {
					return "", err
				}
			}
			if current == path {
				if !info.Mode().IsRegular() {
					return "", errors.New("SQLite database path must designate a regular file")
				}
				return resolved, nil
			}
			if !info.IsDir() {
				return "", errors.New("SQLite database parent path must be a directory")
			}
			tail, err := filepath.Rel(current, path)
			return filepath.Join(resolved, tail), err
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(current) == current {
			return "", err
		}
		current = filepath.Dir(current)
	}
}

func overlapsDatabase(base, other string) bool {
	info, _ := os.Stat(other)
	second := comparable(other)
	for _, file := range Files(base) {
		name := comparable(file)
		if name == second || strings.HasPrefix(second, name+string(filepath.Separator)) {
			return true
		}
		if info != nil {
			if candidate, err := os.Stat(file); err == nil && os.SameFile(info, candidate) {
				return true
			}
		}
	}
	return strings.HasPrefix(second, comparable(base)+".before-")
}

func comparable(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// Files 列出数据库及其固定名称的 SQLite 附属文件，供路径保护和备份排除共用。
func Files(path string) []string {
	return []string{path, path + "-journal", path + "-wal", path + "-shm", path + LockSuffix, path + ".lock"}
}
