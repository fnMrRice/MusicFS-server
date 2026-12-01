package plugincontrol

import (
	"context"
	"maps"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
)

// Details 同时返回插件声明和部署者已批准的实际值。仅读取受管插件自己的字段。
func (m *Manager) Details(ctx context.Context) (Snapshot, error) {
	snapshot := m.SnapshotFor(ctx)
	deployment := m.RuntimeConfig()
	plugins := map[string]config.Plugin{}
	for _, p := range deployment.Plugins {
		plugins[p.PluginID] = p
	}
	for index := range snapshot.Items {
		item := &snapshot.Items[index]
		if item.Plugin == nil {
			continue
		}
		p := plugins[item.PluginID]
		if identity := deployment.PluginOptionIdentity(item.PluginID); identity != nil {
			item.Plugin.Preference = identity.Preference
			item.Plugin.Configuration = identity.Configuration
		}
		var approved [][]string
		if grants, ok := m.runningPermissions[item.PluginID]; ok {
			approved = append(approved, grants.Granted)
		}
		rt, _ := pluginservices.Resolve(item.Plugin, nil, p.Network, approved...)
		item.SettingsAvailable = item.SettingsAvailable || len(item.Plugin.Preference)+len(item.Plugin.Configuration) > 0
		if deployment.PluginOptionIdentity(item.PluginID) != nil {
			preference, configuration, err := deployment.PluginValues(ctx, item.PluginID)
			if err == nil {
				rt.Preference, rt.Configuration = preference, configuration
			} else if item.Storage != nil && ctx.Err() == nil {
				// 数据库配置错误只影响该项，忽略可能包含敏感信息的部分解析结果。
				item.Storage.ConfigurationError = "INVALID_CONFIGURATION"
				item.SettingsAvailable = false
				rt.Preference, rt.Configuration = map[string]any{}, map[string]any{}
			} else {
				return Snapshot{}, err
			}
		}
		projected := map[string]config.Instance{}
		for _, instance := range p.Instances {
			projected[instance.InstanceID] = instance
		}
		var individual []pluginproto.Runtime
		for n := range item.Instances {
			instance, ok := projected[item.Instances[n].InstanceID]
			if !ok {
				continue
			}
			instance = deployment.BindDirectoryInstance(item.PluginID, instance)
			scopes := deployment.Files(item.PluginID, instance).Scopes(ctx)
			for _, root := range instance.Config.MusicRoots {
				if _, err := config.BindDirectory(instance, root.Path); err == nil {
					for _, name := range []string{"resource.file.read", "resource.directory.list"} {
						scopes[name] = append(scopes[name], root.ID)
					}
				}
			}
			instanceRuntime := pluginservices.WithScopes(rt, scopes)
			item.Instances[n].Runtime = &instanceRuntime
			individual = append(individual, instanceRuntime)
		}
		if len(individual) > 0 {
			rt = commonScopes(individual)
		} else {
			rt = pluginservices.WithScopes(rt, deployment.Files(item.PluginID, config.Instance{}).Scopes(ctx))
		}
		item.Runtime = &rt
	}
	return snapshot, nil
}

// commonScopes 在插件一层只显示每个可见实例都拥有的目标，完整范围留在各自的实例。
func commonScopes(instances []pluginproto.Runtime) pluginproto.Runtime {
	common := instances[0]
	common.Permission = maps.Clone(common.Permission)
	for name, grant := range common.Permission {
		shared := slices.Clone(grant.Scope)
		for _, instance := range instances[1:] {
			shared = slices.DeleteFunc(shared, func(id string) bool { return !slices.Contains(instance.Permission[name].Scope, id) })
		}
		grant.Scope = shared
		common.Permission[name] = grant
	}
	return common
}
