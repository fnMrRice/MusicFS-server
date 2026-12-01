package plugincontrol

import (
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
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
		if slices.Contains(item.Identity.Features, resource.Feature) {
			for _, loc := range m.desired.ResourceLocations {
				if slices.Contains(item.Capabilities, loc.Protocol) {
					status.LocationIDs = append(status.LocationIDs, loc.ID)
				}
			}
		}
		result = append(result, Plugin{SettingsAvailable: item.SettingsAvailable, PluginID: item.PluginID, Plugin: item.Identity.Clone(), Version: item.Version, Execution: "native", ConfiguredEnabled: enabled, StateMutable: mutable,
			Builtin: status, Instances: []Instance{}})
	}
	return result
}
