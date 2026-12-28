package config

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

// FileAccess 是单个消费实例获准使用的逻辑根，实际目录由本地资源插件的偏好设置提供。
type FileAccess struct {
	ReadRoots  []string `yaml:"readRoots,omitempty" json:"readRoots,omitempty"`
	WriteRoots []string `yaml:"writeRoots,omitempty" json:"writeRoots,omitempty"`
}

func (a FileAccess) normalized() FileAccess {
	ids := func(v []string) []string {
		out := slices.Clone(v)
		slices.Sort(out)
		return slices.Compact(out)
	}
	return FileAccess{ReadRoots: ids(a.ReadRoots), WriteRoots: ids(a.WriteRoots)}
}

func (a FileAccess) valid() bool {
	a = a.normalized()
	for _, roots := range [][]string{a.ReadRoots, a.WriteRoots} {
		if len(roots) > 64 {
			return false
		}
		for _, id := range roots {
			if !validConfigID(id) || id == "config" || id == "serverConfig" {
				return false
			}
		}
	}
	return true
}

func fileDenied() error {
	return pluginproto.Failure("ACCESS_DENIED", "The file root is not granted to this plugin instance")
}

func fileRoots(value any) (map[string]string, error) {
	roots := map[string]string{}
	if value == nil {
		return roots, nil
	}
	entries, ok := value.([]pluginproto.DirectoryRoot)
	if !ok {
		return nil, domain.Fail("INVALID_ARGUMENT", "A directory list is required")
	}
	for _, entry := range entries {
		if !validConfigID(entry.ID) || entry.ID == "config" || entry.ID == "serverConfig" {
			return nil, domain.Fail("INVALID_ARGUMENT", "Invalid or reserved directory ID")
		}
		path := filepath.Clean(entry.Path)
		if !filepath.IsAbs(entry.Path) || ValidateDirectoryPath(entry.Path) != nil || filepath.Dir(path) == path {
			return nil, domain.Fail("INVALID_ARGUMENT", "An absolute server directory below the filesystem root is required")
		}
		roots[entry.ID] = path
	}
	return roots, nil
}

type filePolicy struct{ read, write map[string]string }

func readFilePolicy(options map[string]any) (filePolicy, error) {
	read, err := fileRoots(options["readRoots"])
	if err != nil {
		return filePolicy{}, err
	}
	write, err := fileRoots(options["writeRoots"])
	if err != nil {
		return filePolicy{}, err
	}
	for id, path := range read {
		if other, ok := write[id]; ok && other != path {
			delete(read, id)
			delete(write, id)
			err = domain.Fail("INVALID_ARGUMENT", "A directory ID must refer to the same path for reading and writing")
		}
	}
	return filePolicy{read, write}, err
}

func (c Config) filePolicy(ctx context.Context) filePolicy {
	if ctx.Err() != nil || c.PluginOptionIdentity(local.PluginID) == nil {
		return filePolicy{}
	}
	return readLocalFilePolicy(c.PluginOptions.dir)
}

func (c Config) validateFilePreferences(preferences map[string]any) error {
	policy, err := readFilePolicy(preferences)
	if err != nil {
		return err
	}
	for _, path := range policy.read {
		if !c.safeFileScope(path, false) {
			return domain.Fail("INVALID_ARGUMENT", "The readable directory overlaps a protected server path")
		}
	}
	for _, path := range policy.write {
		if !c.safeFileScope(path, true) {
			return domain.Fail("INVALID_ARGUMENT", "The writable directory overlaps a protected server path")
		}
	}
	return nil
}

// Files 将调用者固定在单个插件实例。每次操作重读受管配置，额外根的撤销即时生效。
func (c Config) Files(pluginID string, i Instance) *local.FileService {
	grants := i.FileAccess.normalized()
	if pluginconfig.Directories(pluginID) == pluginconfig.ReadOnlyLocalDirectories {
		grants = FileAccess{}
	}
	read, write := grants.ReadRoots, grants.WriteRoots
	enabled := c.ResourcePluginEnabled(local.PluginID) && pluginOptionID.MatchString(pluginID) && filepath.IsLocal(pluginID+".yaml")
	baseline := func(id string) (local.FileScope, bool) {
		if id == "config" && c.PluginOptionIdentity(pluginID) != nil {
			return local.FileScope{Directory: c.PluginOptions.dir, OnlyFile: pluginID + ".yaml"}, true
		}
		if id == "serverConfig" && pluginID == local.PluginID && filepath.IsAbs(c.SourcePath) {
			return local.FileScope{Directory: filepath.Dir(c.SourcePath)}, true
		}
		return local.FileScope{}, false
	}
	extra := func(roots map[string]string, id string, writing bool) (local.FileScope, bool) {
		path := roots[id]
		if path == "" || !c.safeFileScope(path, writing) {
			return local.FileScope{}, false
		}
		return local.FileScope{Directory: path}, true
	}
	service := &local.FileService{}
	service.Resolve = func(ctx context.Context, id string, writing bool) (local.FileScope, error) {
		if enabled {
			if !writing {
				if scope, ok := baseline(id); ok {
					return scope, nil
				}
			}
			if !writing && slices.Contains(read, id) {
				if scope, ok := extra(c.filePolicy(ctx).read, id, false); ok {
					return scope, nil
				}
			}
			if writing && slices.Contains(write, id) {
				if scope, ok := extra(c.filePolicy(ctx).write, id, true); ok {
					return scope, nil
				}
			}
		}
		return local.FileScope{}, fileDenied()
	}
	service.Scopes = func(ctx context.Context) map[string][]string {
		scopes := map[string][]string{}
		if !enabled {
			return scopes
		}
		for _, id := range []string{"config", "serverConfig"} {
			if _, ok := baseline(id); ok {
				scopes["configuration.read"] = append(scopes["configuration.read"], id)
			}
		}
		if len(read)+len(write) == 0 {
			return scopes
		}
		policy := c.filePolicy(ctx)
		for _, id := range read {
			if _, ok := extra(policy.read, id, false); ok {
				scopes["resource.file.read"] = append(scopes["resource.file.read"], id)
				scopes["resource.directory.list"] = append(scopes["resource.directory.list"], id)
			}
		}
		for _, id := range write {
			if _, ok := extra(policy.write, id, true); ok {
				scopes["resource.file.write"] = append(scopes["resource.file.write"], id)
			}
		}
		return scopes
	}
	return service
}

func (c Config) safeFileScope(path string, writing bool) bool {
	private, err := c.privateFileScopePaths(writing)
	return err == nil && outsidePrivatePaths(path, private)
}

func (c Config) privateFileScopePaths(writing bool) ([]string, error) {
	private, err := c.privateDatabaseFiles()
	if err != nil {
		return nil, err
	}
	private = append(private, c.DataRoot, c.MediaRoot, c.CacheRoot, c.Logging.Directory, c.SourcePath, c.TLSCert, c.TLSKey)
	if c.PluginOptions != nil {
		private = append(private, c.PluginOptions.dir)
	}
	if writing {
		private = append(private, c.WebRoot, c.Fingerprinting.FpcalcPath)
		if c.SourcePath != "" {
			private = append(private, filepath.Dir(c.SourcePath))
		}
		if exe, err := os.Executable(); err == nil {
			private = append(private, filepath.Dir(exe))
		}
		for _, p := range c.Plugins {
			private = append(private, p.Executable)
			for _, instance := range p.Instances {
				private = append(private, instance.Config.FFmpegPath, instance.Config.FFprobePath)
			}
		}
	}
	return private, nil
}

func outsidePrivatePaths(path string, private []string) bool {
	for _, p := range private {
		if p != "" && overlaps(path, p) {
			return false
		}
	}
	return true
}
