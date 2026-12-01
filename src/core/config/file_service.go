package config

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// FileAccess 是单个消费实例获准使用的逻辑根，实际目录只在资源插件的只读配置中声明。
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
	text, ok := value.(string)
	if !ok {
		return nil, fileDenied()
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		id, path, ok := strings.Cut(line, "=")
		id, path = strings.TrimSpace(id), strings.TrimSpace(path)
		if !ok || !validConfigID(id) || id == "config" || id == "serverConfig" || !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
			return nil, fileDenied()
		}
		path = filepath.Clean(path)
		if filepath.Dir(path) == path {
			return nil, fileDenied()
		}
		if prior, exists := roots[id]; exists {
			if prior != path {
				return nil, fileDenied()
			}
			continue
		}
		if len(roots) >= 64 {
			return nil, fileDenied()
		}
		roots[id] = path
	}
	return roots, nil
}

type filePolicy struct{ read, write map[string]string }

func (c Config) filePolicy(ctx context.Context) filePolicy {
	_, options, err := c.PluginValues(ctx, local.PluginID)
	if err != nil {
		return filePolicy{}
	}
	read, err := fileRoots(options["readRoots"])
	if err != nil {
		return filePolicy{}
	}
	write, err := fileRoots(options["writeRoots"])
	if err != nil {
		return filePolicy{}
	}
	for id, path := range read {
		if other, ok := write[id]; ok && other != path {
			delete(read, id)
			delete(write, id)
		}
	}
	return filePolicy{read, write}
}

// Files 将调用者固定在单个插件实例。每次操作重读受管配置，额外根的撤销即时生效。
func (c Config) Files(pluginID string, i Instance) *local.FileService {
	grants := i.FileAccess.normalized()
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
	private, err := c.privateDatabaseFiles()
	if err != nil {
		return false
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
	for _, p := range private {
		if p != "" && overlaps(path, p) {
			return false
		}
	}
	return true
}
