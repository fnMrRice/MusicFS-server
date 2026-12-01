package bootstrap

import (
	"context"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
)

// 实例只读自己的设置；部署权限、全局配置及服务端凭据由宿主保管。
func pluginReads(c config.Config, p config.Plugin, i config.Instance) pluginproto.Handler {
	settings, _ := json.Marshal(i.Config)
	return (pluginservices.ReadOnly{
		Network: p.Network, Granted: runtimeGrants(c, p), PluginID: p.PluginID, InstanceID: i.InstanceID, Settings: settings,
		Values:       pluginValues(c, p.PluginID),
		Files:        c.Files(p.PluginID, i),
		DatabasePath: config.PluginDatabasePath(c), DatabaseBackend: config.PluginDatabaseBackend(c),
	}).Handle
}

func pluginValues(c config.Config, id string) func(context.Context) (map[string]any, map[string]any, error) {
	return func(ctx context.Context) (map[string]any, map[string]any, error) { return c.PluginValues(ctx, id) }
}

// 保留启动时统一求得的具体权限。嵌入式调用也按整份装配计算同一结果。
func runtimeGrants(c config.Config, p config.Plugin) []string {
	if p.PermissionsResolved != nil {
		return p.PermissionsResolved.Granted
	}
	return config.ResolvePluginPermissions(c)[p.PluginID].Granted
}
