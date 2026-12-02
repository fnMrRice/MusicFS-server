package pluginproto

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// DirectoryRoot 是目录设置中的一个逻辑根，路径由宿主按其文件系统校验。
type DirectoryRoot struct {
	ID   string `json:"id" yaml:"id"`
	Path string `json:"path" yaml:"path"`
}

var directoryRootID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// 同一逻辑根重复声明时保留首次出现的位置。不同目标不能共用一个标识。
func normalizeDirectoryList(value any) ([]DirectoryRoot, bool) {
	roots := []DirectoryRoot{}
	seen := map[string]string{}
	add := func(root DirectoryRoot) bool {
		if !directoryRootID.MatchString(root.ID) || strings.TrimSpace(root.Path) == "" || len(root.Path) > 4096 ||
			!utf8.ValidString(root.Path) || strings.ContainsRune(root.Path, 0) {
			return false
		}
		if prior, ok := seen[root.ID]; ok {
			return prior == root.Path
		}
		if len(roots) >= 64 {
			return false
		}
		seen[root.ID] = root.Path
		roots = append(roots, root)
		return true
	}
	switch items := value.(type) {
	case []DirectoryRoot:
		if items == nil {
			return nil, false
		}
		for _, item := range items {
			if !add(item) {
				return nil, false
			}
		}
	case []any:
		if items == nil {
			return nil, false
		}
		for _, item := range items {
			fields, ok := item.(map[string]any)
			if !ok || len(fields) != 2 {
				return nil, false
			}
			id, idOK := fields["id"].(string)
			path, pathOK := fields["path"].(string)
			if !idOK || !pathOK || !add(DirectoryRoot{ID: id, Path: path}) {
				return nil, false
			}
		}
	default:
		return nil, false
	}
	return roots, true
}
