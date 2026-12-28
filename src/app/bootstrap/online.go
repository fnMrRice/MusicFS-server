package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
)

func configureOnline(ctx context.Context, c config.Config, log *slog.Logger, origins onlinehost.PlaylistOriginReader, transport http.RoundTripper) (*onlinehost.Service, []onlinehost.Runtime, func(), error) {
	runtimes := []onlinehost.Runtime{}
	workers := []*pluginhost.OnlineWorker{}
	closeAll := func() {
		for _, worker := range workers {
			_ = worker.Close()
		}
	}
	for _, plugin := range c.Plugins {
		platform := config.OnlinePlatform(plugin.PluginID)
		if platform == "" {
			continue
		}
		for _, instance := range plugin.Instances {
			enabled := plugin.CanStart(instance)
			name := instance.Name
			if name == "" {
				name = pluginconfig.Identity(plugin.PluginID).Name
			}
			hash := ""
			if enabled {
				hash = pluginChecksum(plugin)
			}
			owner := domain.LibraryScope
			binding, _ := json.Marshal(struct{ Plugin, Instance, Owner, Binary, Schema string }{plugin.PluginID, instance.InstanceID, owner, hash, pluginproto.OnlineRevision})
			r := onlinehost.Runtime{Owner: owner, InstanceID: instance.InstanceID, Name: name, Platform: platform, ConfigRevision: fmt.Sprintf("%x", sha256.Sum256(binding)), Enabled: enabled}
			if enabled {
				stateDir, err := instanceid.StateDirectory(filepath.Join(c.DataRoot, "online"), instance.InstanceID)
				var worker *pluginhost.OnlineWorker
				if err == nil {
					worker, err = startOnlinePlugin(ctx, plugin, pluginhost.OnlineConfig{HTTPFilesDisabled: !c.ResourcePluginEnabled("musicfs.resource.http"), Transport: transport, HostServices: pluginReads(c, plugin, instance), StateDir: stateDir, Platform: platform, UserID: owner, InstanceID: instance.InstanceID})
				}
				if err != nil {
					log.Warn("online plugin instance unavailable", "pluginId", plugin.PluginID, "instanceId", instance.InstanceID, "errorCode", pluginproto.ErrorCode(err))
				} else {
					r.Provider = worker
					workers = append(workers, worker)
				}
			}
			runtimes = append(runtimes, r)
		}
	}
	service, err := onlinehost.New(runtimes, onlinehost.WithPlaylistCache(filepath.Join(c.CacheRoot, "online-playlists")),
		onlinehost.WithPlaylistOrigins(origins), onlinehost.WithCommentPosting(!c.DisableCommentPosting))
	if err != nil {
		closeAll()
		return nil, nil, nil, err
	}
	return service, runtimes, closeAll, nil
}

// 在线插件也只装配已审核的实现，外部原生制品复用相同的部署审批和摘要验证。
func startOnlinePlugin(ctx context.Context, p config.Plugin, cfg pluginhost.OnlineConfig) (*pluginhost.OnlineWorker, error) {
	cfg.Unsandboxed, cfg.Args, cfg.SHA256 = p.Unsandboxed, p.Args, p.SHA256
	if p.Executable != "" {
		artifact, err := p.LoadArtifact()
		if err != nil {
			return nil, err
		}
		cfg.ApprovedWorker = artifact
	}
	return pluginhost.StartOnline(ctx, cfg)
}
