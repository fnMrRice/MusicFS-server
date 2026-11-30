package config

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"path"
	"path/filepath"
	"regexp"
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

// 显式空表表示拒绝全部位置，序列化时必须与省略字段区分。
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

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func IsResourcePath(path string) bool { return strings.HasPrefix(path, resourcePrefix) }

func splitResourcePath(value string) (string, string, error) {
	id, subdir, slash := strings.Cut(strings.TrimPrefix(value, resourcePrefix), "/")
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

func resourceBoundary(i Instance, target string) (string, string, error) {
	id, _, err := splitResourcePath(target)
	if err != nil {
		return "", "", domain.Fail("ACCESS_DENIED", "A configured resource location is required")
	}
	if _, ok := i.location(id); ok {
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
}

func BindDirectory(i Instance, target string) (DirectoryBinding, error) {
	boundary, err := RootBoundary(i, target)
	if err != nil {
		return DirectoryBinding{}, err
	}
	if !IsResourcePath(target) {
		return DirectoryBinding{Reader: local.Plugin{}, Location: resource.Location{Protocol: "file", Root: boundary}, Path: target, Boundary: boundary}, nil
	}
	id, subdir, _ := splitResourcePath(target)
	loc, _ := i.location(id)
	reader, ok := resourceplugins.ForProtocol(loc.Protocol)
	if !ok {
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
	if IsResourcePath(target) {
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
	}
	r, err := OpenAllowedDirectory(i, target)
	if err != nil {
		return nil, err
	}
	return directoryFS{r.FS(), r.Close}, nil
}

func (c Config) validateLocations(writable []string) error {
	if len(c.ResourceLocations) > 256 {
		return errors.New("too many resource locations")
	}
	seen := map[string]bool{}
	for _, loc := range c.ResourceLocations {
		if _, ok := resourceplugins.ForProtocol(loc.Protocol); !ok || !validConfigID(loc.ID) || seen[loc.ID] || loc.Root == "" || len(loc.Root) > 4096 || strings.IndexFunc(loc.Root, unicode.IsControl) >= 0 {
			return errors.New("invalid or duplicate resource location")
		}
		seen[loc.ID] = true
		if loc.Protocol == "file" {
			if ValidateDirectoryPath(loc.Root) != nil || IsResourcePath(loc.Root) || loc.Host != "" || loc.Port != 0 || loc.Username != "" || loc.PasswordEnv != "" || loc.Domain != "" || loc.UID != 0 || loc.GID != 0 {
				return errors.New("invalid local resource location")
			}
			for _, dir := range writable {
				if overlaps(loc.Root, dir) {
					return errors.New("resource location overlaps writable storage")
				}
			}
			continue
		}
		if loc.Host == "" || len(loc.Host) > 253 || strings.ContainsAny(loc.Host, "/\\@?#") || strings.IndexFunc(loc.Host, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 || strings.Contains(loc.Host, ":") && net.ParseIP(loc.Host) == nil || loc.Port < 0 || loc.Port > 65535 {
			return errors.New("invalid NAS endpoint")
		}
		if loc.Protocol == "smb" && (!resource.ValidPath(loc.Root) || strings.Contains(loc.Root, "/") || loc.Root == "." || loc.PasswordEnv != "" && !envName.MatchString(loc.PasswordEnv) || loc.UID != 0 || loc.GID != 0) {
			return errors.New("invalid SMB share or credentials")
		}
		if loc.Protocol == "nfs" && (!strings.HasPrefix(loc.Root, "/") || len(loc.Root) > 1024 || path.Clean(loc.Root) != loc.Root || loc.Root != "/" && !resource.ValidPath(strings.TrimPrefix(loc.Root, "/")) || loc.Username != "" || loc.PasswordEnv != "" || loc.Domain != "") {
			return errors.New("invalid NFS export or credentials")
		}
	}
	for _, p := range c.Plugins {
		if !pluginconfig.SupportsDirectories(p.PluginID) {
			continue
		}
		for _, i := range p.Instances {
			if i.Permissions == nil {
				continue
			}
			for _, path := range i.Permissions.ReadDirectories {
				if c.ResourceLocations != nil || IsResourcePath(path) {
					id, _, err := splitResourcePath(path)
					if err != nil || !seen[id] {
						return errors.New("directory grant must reference a configured resource location")
					}
				}
			}
		}
	}
	return nil
}
