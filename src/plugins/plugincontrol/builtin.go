package plugincontrol

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
)

// BuiltinStatus 只描述已装配能力与业务开关，不宣称依赖可用或当前正在处理任务。
type BuiltinStatus struct {
	Configured   bool     `json:"configured"`
	Capabilities []string `json:"capabilities"`
	LocationIDs  []string `json:"locationIds,omitempty"`
}

func (m *Manager) algorithmPlugin(id string) bool {
	for _, item := range m.builtins {
		if item.PluginID == id {
			return true
		}
	}
	return false
}

func (m *Manager) builtinPluginsLocked() []Plugin {
	result := make([]Plugin, 0, len(m.builtins))
	for _, item := range m.builtins {
		configured := item.Configured(m.desired)
		status := &BuiltinStatus{Configured: configured, Capabilities: append([]string{}, item.Capabilities...)}
		enabled, mutable := configured, false
		if config.ResourcePlugin(item.PluginID) {
			enabled, mutable = m.desired.ResourcePluginEnabled(item.PluginID), true
			status.Configured = configured && m.activeConfig().ResourcePluginEnabled(item.PluginID)
		}
		if item.PluginID != local.PluginID && slices.Contains(item.Identity.Types, pluginproto.TypeResourceAcquisition) {
			for _, loc := range m.desired.ResourceLocations {
				if slices.Contains(item.Capabilities, loc.Protocol) {
					status.LocationIDs = append(status.LocationIDs, loc.ID)
				}
			}
		}
		result = append(result, Plugin{SettingsAvailable: item.SettingsAvailable, Plugin: item.Identity.Clone(), Version: item.Version, ConfiguredEnabled: enabled, StateMutable: mutable,
			Builtin: status, Instances: []Instance{}})
	}
	return result
}

// 本地读取器的可读目录可随时修改，读取偏好文件时不持有管理器锁。
func populateLocalReaderStatus(items []Plugin, active config.Config) {
	for i := range items {
		item := &items[i]
		if item.Plugin != nil && item.Plugin.ID == local.PluginID && item.Builtin != nil {
			item.Builtin.LocationIDs = active.LocalReadRootIDs()
			item.Builtin.Configured = len(item.Builtin.LocationIDs) > 0
			return
		}
	}
}
