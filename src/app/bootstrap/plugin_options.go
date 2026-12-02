package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginsettings"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

// 插件设置来自每插件 YAML。曲库自身的自动刮削策略仍由原业务仓储保存。
type pluginOptionBackend struct {
	storage.Backend
	files *config.PluginOptionFiles
}

func (b *pluginOptionBackend) GetPluginSettings(ctx context.Context, owner, id string) (settings.Record, error) {
	if b.files.Identity(id) != nil {
		return b.files.GetPluginSettings(ctx, owner, id)
	}
	return b.Backend.GetPluginSettings(ctx, owner, id)
}
func (b *pluginOptionBackend) PutPluginSettings(ctx context.Context, owner, id string, revision int64, values settings.Values) (settings.Record, error) {
	if b.files.Identity(id) != nil {
		return b.files.PutPluginSettings(ctx, owner, id, revision, values)
	}
	return b.Backend.PutPluginSettings(ctx, owner, id, revision, values)
}
func (b *pluginOptionBackend) Available() bool {
	if health, ok := b.Backend.(storage.Availability); ok {
		return health.Available()
	}
	return true
}

// 所有注册来源的偏好都在 Worker 握手前装配，动作仍使用原业务服务。
func bindPluginOptions(files *config.PluginOptionFiles, items []plugincontrol.Plugin, providers []settings.Provider) ([]settings.Provider, error) {
	identities := map[string]*pluginproto.PluginIdentity{}
	idleDatabases := map[string]bool{}
	for _, item := range items {
		if item.Plugin != nil {
			identities[item.Plugin.ID] = item.Plugin.Clone()
			idleDatabases[item.Plugin.ID] = item.Storage != nil && !item.Storage.Selected
		}
	}
	register := func(id *pluginproto.PluginIdentity) error {
		if idleDatabases[id.ID] {
			return files.RegisterIdle(id)
		}
		return files.Register(id)
	}
	bound := map[string]bool{}
	for i, p := range providers {
		id := identities[p.ID]
		if id == nil {
			id = pluginconfig.Identity(p.ID)
		}
		if id == nil {
			id = &pluginproto.PluginIdentity{ID: p.ID, Name: p.Schema.Title}
		}
		providers[i] = settings.BindDeclaration(p, id)
		if err := register(id); err != nil {
			return nil, err
		}
		bound[p.ID] = true
	}
	for _, item := range items {
		if item.Plugin == nil {
			continue
		}
		pluginID := item.Plugin.ID
		if bound[pluginID] {
			continue
		}
		id := identities[pluginID]
		if err := register(id); err != nil {
			return nil, err
		}
		if len(id.Preference)+len(id.Configuration) == 0 {
			continue
		}
		body, err := json.Marshal([][]pluginproto.SettingDeclaration{id.Preference, id.Configuration})
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(body)
		p := settings.Provider{ID: pluginID, Schema: pluginsettings.Schema{Revision: hex.EncodeToString(digest[:]), Title: id.Name, Description: id.Desc, LocalizedTitles: id.LocalizedNames, LocalizedDescriptions: id.LocalizedDescriptions, Actions: []pluginsettings.Action{}}}
		providers = append(providers, settings.BindDeclaration(p, id))
	}
	return providers, nil
}
