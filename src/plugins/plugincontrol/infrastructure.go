package plugincontrol

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// StorageDeclaration 记录宿主已注册的数据库实现及该驱动提供的原生插件声明。
type StorageDeclaration struct {
	Backend  string
	Version  string
	Identity *pluginproto.PluginIdentity
}

type StorageStatus struct {
	Backend            string `json:"backend"`
	Mode               string `json:"mode"`
	Selected           bool   `json:"selected"`
	RuntimeState       string `json:"runtimeState"`
	ConfigurationError string `json:"configurationError,omitempty"`
}

func (m *Manager) initializeStorage(declarations []StorageDeclaration) error {
	m.selectedStorage = m.desired.Storage.Backend
	if m.selectedStorage == "" {
		m.selectedStorage = "sqlite"
	}
	for _, d := range declarations {
		if d.Backend == "" || !pluginproto.ValidPluginVersion(d.Version) || d.Identity == nil || d.Identity.Validate(d.Identity.ID) != nil ||
			d.Identity.Execution != "native" || !slices.Contains(d.Identity.Types, "database") {
			return domain.Fail("INVALID_ARGUMENT", "Invalid database plugin declaration")
		}
		if slices.ContainsFunc(m.databases, func(other StorageDeclaration) bool {
			return other.Backend == d.Backend || other.Identity.ID == d.Identity.ID
		}) ||
			slices.ContainsFunc(m.desired.Plugins, func(p config.Plugin) bool { return p.PluginID == d.Identity.ID }) || m.algorithmPlugin(d.Identity.ID) {
			return domain.Fail("CONFLICT", "Duplicate database plugin declaration")
		}
		d.Identity = d.Identity.Clone()
		m.databases = append(m.databases, d)
	}
	if len(declarations) > 0 && !slices.ContainsFunc(declarations, func(d StorageDeclaration) bool { return d.Backend == m.selectedStorage }) {
		return domain.Fail("UNSUPPORTED", "Selected database plugin is not registered")
	}
	return nil
}

func (m *Manager) databasePlugin(id string) bool {
	return slices.ContainsFunc(m.databases, func(d StorageDeclaration) bool { return d.Identity.ID == id })
}

func (m *Manager) storagePluginsLocked() []Plugin {
	plugins := make([]Plugin, 0, len(m.databases))
	for _, d := range m.databases {
		status := &StorageStatus{Backend: d.Backend, Mode: "builtin", Selected: d.Backend == m.selectedStorage, RuntimeState: "idle"}
		if status.Selected {
			status.RuntimeState = "unknown"
			if m.repo != nil {
				status.RuntimeState = "ready"
			}
			if availability, ok := m.repo.(interface{ Available() bool }); ok && !availability.Available() {
				status.RuntimeState = "unavailable"
			}
		}
		plugins = append(plugins, Plugin{
			PluginID: d.Identity.ID, Plugin: d.Identity.Clone(), Execution: d.Identity.Execution, Version: d.Version,
			Required: true, ConfiguredEnabled: true, SettingsAvailable: len(d.Identity.Preference)+len(d.Identity.Configuration) != 0,
			Storage: status, Instances: []Instance{},
		})
	}
	return plugins
}
