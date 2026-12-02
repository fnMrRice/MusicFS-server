package plugincontrol

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

const directoryPageSize = 100
const directoryMaxOffset = 1000000

type Directory struct {
	Kind             string  `json:"kind,omitempty"`
	SizeBytes        *int64  `json:"sizeBytes,omitempty"`
	Name             string  `json:"name"`
	Path             string  `json:"path"`
	Available        bool    `json:"available"`
	ConfiguredRootID *string `json:"configuredRootId"`
}

type Directories struct {
	Revision         string      `json:"revision"`
	Path             *string     `json:"path"`
	ParentPath       *string     `json:"parentPath"`
	Items            []Directory `json:"items"`
	NextCursor       *string     `json:"nextCursor"`
	ConfiguredRootID *string     `json:"configuredRootId"`
}

// Directories is an administrator-only deployment view. It works before a local
// provider has selected any music roots or started its worker.
func (m *Manager) Directories(ctx context.Context, id, path, cursor string) (Directories, error) {
	return m.ListEntries(ctx, id, path, cursor, "")
}

// ListEntries 的空筛选沿用目录选择器的响应，显式筛选则返回带类型的资源列表。
func (m *Manager) ListEntries(ctx context.Context, id, path, cursor, kind string) (Directories, error) {
	if !resource.ValidKind(kind) {
		return Directories{}, domain.Fail("INVALID_ARGUMENT", "Invalid resource listing kind")
	}
	m.mu.Lock()
	r := m.runtimes[id]
	if r == nil {
		m.mu.Unlock()
		return Directories{}, domain.Fail("NOT_FOUND", "Plugin instance not found")
	}
	p, instance, revision := r.plugin, r.instance, m.revision
	m.mu.Unlock()
	if !pluginconfig.SupportsDirectories(p.PluginID) {
		return Directories{}, domain.Fail("UNSUPPORTED", "This plugin does not support music directory selection")
	}
	page := Directories{Revision: revision, Items: []Directory{}}
	scope := id + "\x00" + revision + "\x00"
	if kind != "" {
		scope += kind + "\x00"
	}
	if path == "" {
		return allowedDirectoryPage(ctx, instance, scope, cursor, kind, page)
	}
	if err := config.ValidateDirectoryPath(path); err != nil {
		return page, err
	}
	_, rel, err := config.DirectoryBoundary(instance, path)
	if err != nil {
		return page, err
	}
	root, err := config.OpenDirectory(ctx, instance, path)
	if err != nil {
		return page, err
	}
	defer root.Close()
	file, err := root.Open(".")
	if err != nil {
		return page, directoryUnavailable()
	}
	defer file.Close()
	dir, ok := file.(fs.ReadDirFile)
	if !ok {
		return page, directoryUnavailable()
	}
	info, err := file.Stat()
	if err != nil {
		return page, directoryUnavailable()
	}
	if !config.IsResourcePath(path) {
		path = filepath.Clean(path)
	}
	page.Path = &path
	configuredID := config.ConfiguredDirectoryIDs(instance)
	page.ConfiguredRootID = configuredID(path)
	if rel != "." {
		parent := filepath.Dir(path)
		if config.IsResourcePath(path) {
			parent = path[:strings.LastIndexByte(path, '/')]
		}
		page.ParentPath = &parent
	}
	scope += path + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
	offset, err := directoryOffset(cursor, scope)
	if err != nil {
		return page, err
	}
	if kind != "" {
		items, err := resource.List(ctx, root, ".", kind, offset, directoryPageSize)
		if err != nil {
			return page, directoryUnavailable()
		}
		for _, item := range items.Entries {
			child := childPath(path, item.Name)
			entry := Directory{Name: item.Name, Path: child, Kind: item.Kind, SizeBytes: item.SizeBytes}
			if item.Kind == "directory" {
				entry.ConfiguredRootID = configuredID(child)
				entry.Available = readableDirectory(root, item.Name)
			} else {
				// 文件已返回属性；列目录时不打开媒体正文，真正读取时再校验权限。
				entry.Available = true
			}
			page.Items = append(page.Items, entry)
		}
		if items.NextOffset != nil {
			page.NextCursor = directoryCursor(scope, *items.NextOffset)
		}
		return page, nil
	}
	// Both allocation and the amount of skipped work are bounded. File entries
	// count toward a page but are never returned to the administrator.
	for skipped := 0; skipped < offset; {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		n := min(directoryPageSize, offset-skipped)
		entries, err := dir.ReadDir(n)
		skipped += len(entries)
		if err != nil || len(entries) == 0 {
			return page, expiredDirectoryCursor()
		}
	}
	entries, err := dir.ReadDir(directoryPageSize)
	if err != nil && err != io.EOF {
		return page, directoryUnavailable()
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			info, err := fs.Stat(root, entry.Name())
			isDir = err == nil && info.IsDir()
		}
		if !isDir {
			continue
		}
		child := childPath(path, entry.Name())
		if config.ValidateDirectoryPath(child) != nil {
			continue
		}
		page.Items = append(page.Items, Directory{Name: entry.Name(), Path: child, Available: readableDirectory(root, entry.Name()), ConfiguredRootID: configuredID(child)})
	}
	if len(entries) == directoryPageSize {
		page.NextCursor = directoryCursor(scope, offset+len(entries))
	}
	return page, nil
}

func childPath(parent, name string) string {
	if config.IsResourcePath(parent) {
		return parent + "/" + name
	}
	return filepath.Join(parent, name)
}

func allowedDirectoryPage(ctx context.Context, instance config.Instance, scope, cursor, kind string, page Directories) (Directories, error) {
	offset, err := directoryOffset(cursor, scope)
	if err != nil {
		return page, err
	}
	paths := config.AllowedDirectories(instance)
	if offset > len(paths) {
		return page, expiredDirectoryCursor()
	}
	if kind == "file" {
		return page, nil
	}
	end := min(len(paths), offset+directoryPageSize)
	configuredID := config.ConfiguredDirectoryIDs(instance)
	logicalNames := make(map[string]int, len(paths))
	for _, path := range paths {
		if config.IsResourcePath(path) {
			logicalNames[path[strings.LastIndexByte(path, '/')+1:]]++
		}
	}
	for _, path := range paths[offset:end] {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		name := filepath.Base(path)
		if config.IsResourcePath(path) {
			name = path[strings.LastIndexByte(path, '/')+1:]
			if logicalNames[name] > 1 {
				name = path
			}
		} else {
			path = filepath.Clean(path)
		}
		available := false
		if config.ValidateDirectoryPath(path) == nil {
			if root, err := config.OpenDirectory(ctx, instance, path); err == nil {
				available = readableDirectory(root, ".")
				root.Close()
			}
		}
		item := Directory{Name: name, Path: path, Available: available, ConfiguredRootID: configuredID(path)}
		if kind != "" {
			item.Kind = "directory"
		}
		page.Items = append(page.Items, item)
	}
	if end < len(paths) {
		page.NextCursor = directoryCursor(scope, end)
	}
	return page, nil
}

func readableDirectory(root fs.FS, name string) bool {
	file, err := root.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	dir, ok := file.(fs.ReadDirFile)
	if !ok {
		return false
	}
	_, err = dir.ReadDir(1)
	return err == nil || err == io.EOF
}

func directoryCursor(scope string, offset int) *string {
	value := fmt.Sprintf("%x:%d", sha256.Sum256([]byte(scope)), offset)
	encoded := base64.RawURLEncoding.EncodeToString([]byte(value))
	return &encoded
}

func directoryOffset(cursor, scope string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	if len(cursor) > 256 {
		return 0, invalidDirectoryCursor()
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	parts := strings.Split(string(raw), ":")
	if err != nil || len(parts) != 2 || len(parts[0]) != 64 {
		return 0, invalidDirectoryCursor()
	}
	offset, err := strconv.Atoi(parts[1])
	if err != nil || offset <= 0 || offset > directoryMaxOffset || strconv.Itoa(offset) != parts[1] {
		return 0, invalidDirectoryCursor()
	}
	if parts[0] != fmt.Sprintf("%x", sha256.Sum256([]byte(scope))) {
		return 0, expiredDirectoryCursor()
	}
	return offset, nil
}

func invalidDirectoryCursor() error {
	return domain.Fail("INVALID_ARGUMENT", "Invalid directory cursor")
}

func expiredDirectoryCursor() error {
	return domain.Fail("CURSOR_EXPIRED", "Directory cursor expired; restart directory browsing")
}

func directoryUnavailable() error {
	return domain.Fail("SOURCE_UNAVAILABLE", "Music directory is unavailable")
}
