package config

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"go.yaml.in/yaml/v3"
)

const resourcePrefix = "resource://"
const localReaderPrefix = "local://"

// 显式空表表示没有部署的资源位置，序列化时必须与省略字段区分。
type ResourceLocations []resource.Location

func (l ResourceLocations) IsZero() bool { return l == nil }

// AUTH_SYS 省略身份时使用匿名 UID/GID，管理员可显式选择包括 0 在内的其他身份。
func (l *ResourceLocations) UnmarshalYAML(node *yaml.Node) error {
	var locations []resource.Location
	if err := node.Decode(&locations); err != nil {
		return err
	}
	for idx, fields := range node.Content {
		if locations[idx].Protocol != "nfs" {
			continue
		}
		if yamlField(fields, "uid") == nil {
			locations[idx].UID = 65534
		}
		if yamlField(fields, "gid") == nil {
			locations[idx].GID = 65534
		}
	}
	*l = locations
	return nil
}

func (l ResourceLocations) MarshalYAML() (any, error) {
	var node yaml.Node
	if err := node.Encode([]resource.Location(l)); err != nil {
		return nil, err
	}
	for idx, loc := range l {
		if loc.Protocol != "nfs" {
			continue
		}
		if err := setNode(node.Content[idx], "uid", loc.UID); err != nil {
			return nil, err
		}
		if err := setNode(node.Content[idx], "gid", loc.GID); err != nil {
			return nil, err
		}
	}
	return &node, nil
}

func IsLocalReaderPath(path string) bool { return strings.HasPrefix(path, localReaderPrefix) }

func IsResourcePath(path string) bool {
	return IsLocalReaderPath(path) || strings.HasPrefix(path, resourcePrefix)
}

func locationPrefix(path string) string {
	if IsLocalReaderPath(path) {
		return localReaderPrefix
	}
	return resourcePrefix
}

func localGrantPrefix(policy pluginconfig.DirectoryPolicy) string {
	switch policy {
	case pluginconfig.ReadOnlyLocalDirectories:
		return resourcePrefix
	case pluginconfig.ReaderDirectories:
		return localReaderPrefix
	}
	return ""
}

// LocalResourcePath 供离线维护按消费插件解析本机目录，以核对备份目标是否与音乐目录重叠。
func (c Config) LocalResourcePath(pluginID, value string) (string, error) {
	id, subdir, err := splitResourcePath(value)
	if err != nil {
		return "", err
	}
	var root string
	policy := pluginconfig.Directories(pluginID)
	if prefix := localGrantPrefix(policy); prefix != "" {
		if prefix != locationPrefix(value) {
			return "", nil
		}
		// 停用之后依然要避免把备份写进已配置的原盘目录。
		root = readLocalFilePolicy(filepath.Join(c.DataRoot, "plugin-config")).read[id]
	} else if policy == pluginconfig.InstanceDirectories && !IsLocalReaderPath(value) {
		for _, loc := range c.ResourceLocations {
			if loc.ID == id && loc.Protocol == "file" {
				root = loc.Root
				break
			}
		}
	}
	if root == "" {
		return "", nil
	}
	relative, err := filepath.Localize(subdir)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, relative), nil
}

// BindDirectoryInstance 让管理器与运行时按来源绑定到相同的读取器和目录授权。
func (c Config) BindDirectoryInstance(pluginID string, i Instance) Instance {
	i.disabledResourcePlugins = c.DisabledResourcePlugins
	i.localReader = nil
	policy := pluginconfig.Directories(pluginID)
	if policy == pluginconfig.InstanceDirectories {
		i.resourceLocations = c.ResourceLocations
		return i
	}
	// 未声明目录能力时显式绑定空集合，防止沿用之前的授权或回退到物理路径。
	i.resourceLocations = ResourceLocations{}
	prefix := localGrantPrefix(policy)
	if prefix == "" {
		return i
	}
	i.localReader = newLocalDirectoryAuthority(c, prefix)
	if policy == pluginconfig.ReaderDirectories {
		for _, location := range c.ResourceLocations {
			if location.Protocol != "file" {
				i.resourceLocations = append(i.resourceLocations, location)
			}
		}
	}
	if i.Permissions != nil || len(i.Config.MusicRoots) == 0 || validateRootAuthority(i, i.Config.MusicRoots) != nil {
		i.PendingConfiguration = true
	}
	return i
}

func (i Instance) usesResourceLocations() bool {
	return i.localReader != nil || i.resourceLocations != nil
}

func splitResourcePath(value string) (string, string, error) {
	id, subdir, slash := strings.Cut(strings.TrimPrefix(value, locationPrefix(value)), "/")
	if !IsResourcePath(value) || !validConfigID(id) || len(value) > 4096 || slash && (!resource.ValidPath(subdir) || subdir == ".") {
		return "", "", domain.Fail("INVALID_ARGUMENT", "Invalid resource location path")
	}
	if !slash {
		subdir = "."
	}
	return id, subdir, nil
}

func (i Instance) location(id string) (resource.Location, bool) {
	for _, loc := range i.resourceLocations {
		if loc.ID == id {
			return loc, true
		}
	}
	return resource.Location{}, false
}

func (i Instance) resolveLocation(target, id string) (resource.Location, bool) {
	prefix := locationPrefix(target)
	if i.localReader != nil && prefix == i.localReader.prefix {
		return i.localReader.location(id)
	}
	if prefix == resourcePrefix {
		return i.location(id)
	}
	return resource.Location{}, false
}

func resourceBoundary(i Instance, target string) (string, string, error) {
	id, subdir, err := splitResourcePath(target)
	if err != nil {
		return "", "", domain.Fail("ACCESS_DENIED", "A configured resource location is required")
	}
	if _, ok := i.resolveLocation(target, id); ok {
		if i.Permissions == nil {
			return locationPrefix(target) + id, subdir, nil
		}
		boundary := ""
		for _, allowed := range AllowedDirectories(i) {
			if (target == allowed || strings.HasPrefix(target, allowed+"/")) && len(allowed) > len(boundary) {
				boundary = allowed
			}
		}
		if boundary != "" {
			if target == boundary {
				return boundary, ".", nil
			}
			return boundary, strings.TrimPrefix(target, boundary+"/"), nil
		}
	}
	return "", "", domain.Fail("ACCESS_DENIED", "Resource location is outside deployment permissions")
}

// DirectoryBinding 包含完成授权后的读取插件和根，仅供宿主使用。
type DirectoryBinding struct {
	Reader                       resource.Plugin
	Location                     resource.Location
	Subdirectory, Boundary, Path string
	OpenLocal                    func() (*os.Root, error)
	// 本地音乐写回须同时具有部署的写回授权。每次实际写入前再打开当前可写目录。
	OpenWritable func() (*os.Root, error)
}

func BindDirectory(i Instance, target string) (DirectoryBinding, error) {
	boundary, err := RootBoundary(i, target)
	if err != nil {
		return DirectoryBinding{}, err
	}
	if !IsResourcePath(target) {
		if slices.Contains(i.disabledResourcePlugins, (local.Plugin{}).Descriptor().ID) {
			return DirectoryBinding{}, domain.Fail("UNSUPPORTED", "Local resource provider is disabled")
		}
		return DirectoryBinding{Reader: local.Plugin{}, Location: resource.Location{Protocol: "file", Root: boundary}, Path: target, Boundary: boundary}, nil
	}
	id, subdir, _ := splitResourcePath(target)
	loc, ok := i.resolveLocation(target, id)
	if !ok {
		return DirectoryBinding{}, domain.Fail("ACCESS_DENIED", "The directory is no longer granted")
	}
	reader, ok := resourceplugins.ForProtocol(loc.Protocol)
	if !ok || slices.Contains(i.disabledResourcePlugins, reader.Descriptor().ID) {
		return DirectoryBinding{}, domain.Fail("UNSUPPORTED", "Resource protocol unavailable")
	}
	b := DirectoryBinding{Reader: reader, Location: loc, Subdirectory: subdir, Path: target, Boundary: boundary}
	if loc.Protocol == "file" {
		_, allowed, _ := splitResourcePath(boundary)
		selected, err := filepath.Localize(subdir)
		if err != nil {
			return DirectoryBinding{}, domain.Fail("INVALID_ARGUMENT", "Invalid local directory path")
		}
		root, err := filepath.Localize(allowed)
		if err != nil {
			return DirectoryBinding{}, domain.Fail("INVALID_ARGUMENT", "Invalid local directory boundary")
		}
		b.Path, b.Boundary = filepath.Join(loc.Root, selected), filepath.Join(loc.Root, root)
		if i.localReader != nil {
			b.OpenLocal = i.localReader.opener(b, false)
			if IsLocalReaderPath(target) {
				b.OpenWritable = i.localReader.opener(b, true)
			}
		}
	}
	return b, nil
}

type directoryFS struct {
	fs.FS
	close func() error
}

func (d directoryFS) Close() error { return d.close() }

func OpenDirectory(ctx context.Context, i Instance, target string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := BindDirectory(i, target)
	if err != nil {
		return nil, err
	}
	if b.Location.Protocol != "file" {
		r, err := b.Reader.OpenRoot(ctx, b.Location, b.Subdirectory)
		if err == nil {
			return r, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, domain.Fail("SOURCE_UNAVAILABLE", "Resource directory is unavailable")
	}
	r, err := openBoundLocalDirectory(b)
	if err != nil {
		return nil, err
	}
	return directoryFS{r.FS(), r.Close}, nil
}

func (c Config) validateLocations(writable []string) error {
	disabled := map[string]bool{}
	for _, id := range c.DisabledResourcePlugins {
		if !ResourcePlugin(id) || disabled[id] {
			return errors.New("invalid or duplicated disabled resource plugin")
		}
		disabled[id] = true
	}
	if len(c.ResourceLocations) > 256 {
		return errors.New("too many resource locations")
	}
	seen := map[string]bool{}
	for _, loc := range c.ResourceLocations {
		reader, ok := resourceplugins.ForProtocol(loc.Protocol)
		if !ok || !validConfigID(loc.ID) || seen[loc.ID] || loc.Root == "" || len(loc.Root) > 4096 || strings.IndexFunc(loc.Root, unicode.IsControl) >= 0 {
			return errors.New("invalid or duplicate resource location")
		}
		seen[loc.ID] = true
		if err := reader.ValidateLocation(loc); err != nil {
			return err
		}
		if loc.Protocol == "file" {
			if ValidateDirectoryPath(loc.Root) != nil || IsResourcePath(loc.Root) {
				return errors.New("invalid local resource location")
			}
			for _, dir := range writable {
				if overlaps(loc.Root, dir) {
					return errors.New("resource location overlaps writable storage")
				}
			}
		}
	}
	for _, p := range c.Plugins {
		policy := pluginconfig.Directories(p.PluginID)
		if policy == pluginconfig.NoDirectories {
			continue
		}
		for _, i := range p.Instances {
			if policy == pluginconfig.ReadOnlyLocalDirectories && (i.Permissions != nil || len(i.FileAccess.ReadRoots)+len(i.FileAccess.WriteRoots) != 0) {
				return errors.New("read-only directory sources only accept the local file reader's readable directories")
			}
			if i.Permissions == nil {
				continue
			}
			if policy == pluginconfig.ReaderDirectories {
				return errors.New("reader-managed sources use local reader preferences and remote reader locations for directory access")
			}
			for _, path := range i.Permissions.ReadDirectories {
				if c.ResourceLocations != nil || IsResourcePath(path) {
					id, _, err := splitResourcePath(path)
					if err != nil || IsLocalReaderPath(path) || !seen[id] {
						return errors.New("directory grant must reference a configured resource location")
					}
				}
			}
		}
	}
	return nil
}
