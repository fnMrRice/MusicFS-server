package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"log/slog"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/plugins/audioruntime"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

// 已停用的来源也保留实例归属，已入库的插件内编号仍引用原插件。
func musicSourcePlugins(c config.Config) map[string]string {
	providers := make(map[string]string)
	for _, plugin := range c.Plugins {
		if pluginconfig.Role(plugin.PluginID) == "provider" {
			for _, instance := range plugin.Instances {
				providers[instance.InstanceID] = plugin.PluginID
			}
		}
	}
	return providers
}

// 父插件和实例必须同时显式启用；禁用项只保留提供者身份，不检查运行依赖。
func configurePlugins(ctx context.Context, c config.Config, log *slog.Logger) ([]library.Runtime, audioruntime.Processor, audioruntime.Decoder, audioruntime.Probe) {
	var runtimes []library.Runtime
	var processor audioruntime.Processor
	var decoder audioruntime.Decoder
	var probe audioruntime.Probe
	for _, plugin := range c.Plugins {
		for _, instance := range plugin.Instances {
			enabled := plugin.CanStart(instance)
			var err error
			switch {
			case pluginconfig.SupportsDirectories(plugin.PluginID):
				name := instance.Name
				if name == "" {
					name = pluginconfig.Identity(plugin.PluginID).Name
				}
				defaults, defaultsErr := config.EffectiveImportDefaults(plugin.PluginID, instance)
				declaration := pluginconfig.Configuration(plugin.PluginID)
				binaryHash := ""
				if enabled {
					binaryHash = pluginChecksum(plugin)
				}
				rootNames := map[string]string{}
				rootDefaults := map[string]pluginproto.ImportOptions{}
				for _, root := range instance.Config.MusicRoots {
					rootNames[root.ID] = root.Name
					if root.ImportDefaults != nil {
						rootOptions, rootErr := config.EffectiveRootImportDefaults(plugin.PluginID, instance, root)
						if rootErr != nil {
							defaultsErr = rootErr
						}
						rootDefaults[root.ID] = rootOptions
					}
				}
				// The bundled plugin owns its declaration even before roots are selected.
				// A successfully verified worker declaration supersedes this fallback.
				registered, _ := pluginconfig.Lookup(plugin.PluginID)
				r := library.Runtime{ID: instance.InstanceID, Name: name, Owner: domain.LibraryScope, SourceType: registered.SourceType, StableHash: true, Plugin: pluginconfig.Identity(plugin.PluginID),
					ImportDefaults: defaults, RootImportDefaults: rootDefaults, Configuration: declaration, RootNames: rootNames,
					ConfigRevision: providerConfigRevision(instance, binaryHash, defaults)}
				err = defaultsErr
				if enabled && err == nil {
					roots := make([]sourceaccess.RootConfig, 0, len(instance.Config.MusicRoots))
					for _, root := range instance.Config.MusicRoots {
						b, boundaryErr := config.BindDirectory(instance, root.Path)
						if boundaryErr != nil {
							err = boundaryErr
							break
						}
						roots = append(roots, sourceaccess.RootConfig{ID: root.ID, Path: b.Path, Boundary: b.Boundary, Location: b.Location, Reader: b.Reader, Subdirectory: b.Subdirectory, OpenLocal: b.OpenLocal, OpenWritable: b.OpenWritable})
						if b.Location.Protocol != "file" {
							r.StableHash = false
						}
					}
					if err == nil {
						var stateDir string
						stateDir, err = instanceid.StateDirectory(filepath.Join(c.DataRoot, "providers"), instance.InstanceID)
						if err == nil {
							r.Worker, err = startDirectoryPlugin(ctx, c, plugin, instance, roots, stateDir, r)
						}
					}
					if err == nil {
						// The verified worker must describe the same official options used by YAML.
						workerConfig := r.Worker.Manifest.Configuration
						if workerConfig == nil || workerConfig.SchemaRevision != declaration.SchemaRevision || workerConfig.ValidateOptions(defaults) != nil {
							r.Worker.Close()
							r.Worker = nil
							err = fmt.Errorf("PROTOCOL_MISMATCH: provider configuration declaration mismatch")
						} else {
							r.Configuration = workerConfig
						}
					}
				}
				runtimes = append(runtimes, r)
			default:
				if enabled {
					if factory, ok := audioFactory(plugin.PluginID); ok {
						var value AudioInstance
						value, err = createAudioInstance(ctx, factory, c, plugin, instance)
						if err == nil {
							if factory.Processing {
								processor, probe = value.Processor, value.Probe
							} else {
								decoder = value.Decoder
							}
						}
					}
				}
			}
			if err != nil {
				log.Warn("plugin instance unavailable", "pluginId", plugin.PluginID, "instanceId", instance.InstanceID, "errorCode", pluginproto.ErrorCode(err))
			}
		}
	}
	return runtimes, processor, decoder, probe
}

func startDirectoryPlugin(ctx context.Context, c config.Config, p config.Plugin, i config.Instance, roots []sourceaccess.RootConfig, stateDir string, r library.Runtime) (*pluginhost.Worker, error) {
	worker := pluginhost.Config{Granted: runtimeGrants(c, p), PluginID: p.PluginID, Unsandboxed: p.Unsandboxed, Network: p.Network,
		Values: pluginValues(c, p.PluginID), Files: c.Files(p.PluginID, i),
		Args: p.Args, SHA256: p.SHA256, InstanceID: i.InstanceID, UserID: domain.LibraryScope, Roots: roots,
		StateDir: stateDir, DatabasePath: config.PluginDatabasePath(c), DatabaseBackend: config.PluginDatabaseBackend(c)}
	if !p.InProcess() {
		artifact, err := p.LoadArtifact()
		if err != nil {
			return nil, err
		}
		worker.Artifact = artifact
	}
	// 插件只取得根 ID、展示名与自己的有效配置；文件句柄及部署路径保留在宿主。
	settings := struct {
		Name               string                               `json:"name"`
		Roots              map[string]string                    `json:"roots"`
		ImportDefaults     pluginproto.ImportOptions            `json:"importDefaults"`
		RootImportDefaults map[string]pluginproto.ImportOptions `json:"rootImportDefaults"`
		Watch              *config.WatchConfig                  `json:"watch,omitempty"`
	}{i.Name, r.RootNames, r.ImportDefaults, r.RootImportDefaults, i.Config.Watch}
	var err error
	worker.Settings, err = json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	return pluginhost.Start(ctx, worker)
}
