package plugincontrol

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

type runtime struct {
	plugin      config.Plugin
	instance    config.Instance
	gate        *Gate
	hooks       Hooks
	state       string
	generation  int64
	reason      *string
	running     bool
	reconfigure bool
	force       bool
	attempted   bool
	stopFailed  bool
}
type pendingOperation struct {
	Operation
	dirty bool
}
type Manager struct {
	activeDisabledResources []string
	runningPermissions      map[string]config.PluginPermissions
	optionFiles             *config.PluginOptionFiles
	mu                      sync.Mutex
	store                   *config.Store
	repo                    Repository
	desired                 config.Config
	runtimes                map[string]*runtime
	pending                 map[string]*pendingOperation
	revision, applied       string
	ctx                     context.Context
	cancel                  context.CancelFunc
	done                    chan struct{}
	started                 bool
	sequence                int64
	subscribers             map[chan Event]struct{}
	selectedStorage         string
	databases               []StorageDeclaration
	builtins                []BuiltinDeclaration
}

func New(ctx context.Context, desired config.Config, store *config.Store, repo Repository, databases ...StorageDeclaration) (*Manager, error) {
	return NewWithBuiltins(ctx, desired, store, repo, BuiltinCatalog(), databases...)
}

// NewWithBuiltins 允许替代装配精确注入算法清单，避免管理视图误报官方实现。
func NewWithBuiltins(ctx context.Context, desired config.Config, store *config.Store, repo Repository, builtins []BuiltinDeclaration, databases ...StorageDeclaration) (*Manager, error) {
	desired.Plugins = slices.Clone(desired.Plugins)
	resolved := desired.BindPluginPermissions()
	run, cancel := context.WithCancel(ctx)
	m := &Manager{activeDisabledResources: slices.Clone(desired.DisabledResourcePlugins), runningPermissions: resolved, optionFiles: desired.PluginOptions, store: store, repo: repo, desired: desired, runtimes: map[string]*runtime{}, pending: map[string]*pendingOperation{}, ctx: run, cancel: cancel, done: make(chan struct{}), subscribers: map[chan Event]struct{}{}}
	seen := map[string]bool{}
	for _, declaration := range builtins {
		if err := declaration.validate(); err != nil {
			cancel()
			return nil, err
		}
		if seen[declaration.PluginID] {
			cancel()
			return nil, domain.Fail("CONFLICT", "Duplicate builtin algorithm declaration")
		}
		seen[declaration.PluginID] = true
		// 同一插件提供内容类型和可配置来源时，管理页以可操作的来源实例展示一次。
		if slices.ContainsFunc(desired.Plugins, func(p config.Plugin) bool { return p.PluginID == declaration.PluginID }) {
			continue
		}
		m.builtins = append(m.builtins, declaration.clone())
	}
	if err := m.initializeStorage(databases); err != nil {
		cancel()
		return nil, err
	}
	if store != nil {
		snap := store.Snapshot()
		m.revision = snap.Revision
	}
	if repo != nil {
		if err := repo.RecoverPluginOperations(ctx); err != nil {
			cancel()
			return nil, err
		}
	}
	for _, p := range desired.Plugins {
		if !pluginproto.ValidPluginVersion(pluginconfig.Version(p.PluginID)) {
			cancel()
			return nil, domain.Fail("INVALID_ARGUMENT", "Plugin release version is required")
		}
		for _, i := range p.Instances {
			i = desired.BindDirectoryInstance(p.PluginID, i)
			m.runtimes[i.InstanceID] = &runtime{plugin: p, instance: i, gate: NewGate(p.CanStart(i)), state: "disabled", generation: 1}
		}
	}
	return m, nil
}
func (m *Manager) Gate(id string) *Gate {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runtimes[id]; r != nil {
		return r.gate
	}
	return nil
}

// RuntimeConfig 返回进程当前生效的开关与授权，包含仅对宿主可见的部署路径。
func (m *Manager) RuntimeConfig() config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.desired
	if m.store != nil {
		c = m.store.Current()
	}
	c.PluginOptions = m.optionFiles
	c.DisabledResourcePlugins = slices.Clone(m.activeDisabledResources)
	c.Plugins = append([]config.Plugin(nil), c.Plugins...)
	for pi := range c.Plugins {
		p := &c.Plugins[pi]
		p.Instances = append([]config.Instance(nil), p.Instances...)
		for ii := range p.Instances {
			i := &p.Instances[ii]
			if r := m.runtimes[i.InstanceID]; r != nil {
				p.Enabled, i.Enabled = r.plugin.Enabled, r.instance.Enabled
				if r.plugin.PermissionsResolved != nil {
					grants := r.plugin.PermissionsResolved.Clone()
					p.PermissionsResolved = &grants
				}
				*i = c.BindDirectoryInstance(p.PluginID, *i)
				i.PendingConfiguration = r.instance.PendingConfiguration
			}
		}
	}
	return c
}

func (m *Manager) activeConfig() config.Config {
	c := m.desired
	c.DisabledResourcePlugins = m.activeDisabledResources
	return c
}

// Register binds an already initialized official runtime before Start.
func (m *Manager) Register(id string, h Hooks, ready bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runtimes[id]
	if r == nil || m.started {
		return domain.Fail("CONFLICT", "Plugin runtime registration is closed")
	}
	r.hooks = h
	r.running = ready
	r.attempted = true
	if r.plugin.PermissionsResolved != nil && len(r.plugin.PermissionsResolved.Missing) > 0 {
		r.state = "disabled"
		code := "PERMISSION_MISSING"
		r.reason = &code
		r.gate.SetAccepting(false, false)
		return nil
	}
	if r.plugin.Pending(r.instance) {
		r.state = "pending_configuration"
		code := "CONFIGURATION_REQUIRED"
		r.reason = &code
		r.gate.SetAccepting(false, false)
		return nil
	}
	if r.plugin.CanStart(r.instance) {
		if ready {
			r.state = "ready"
			r.gate.SetAccepting(true, false)
		} else {
			r.state = "failed"
			r.gate.SetUnavailable("SOURCE_OFFLINE", false)
			reason := "START_FAILED"
			r.reason = &reason
		}
	}
	return nil
}
func (m *Manager) Start() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.publishLocked()
	m.mu.Unlock()
	go m.run()
}
func (m *Manager) Close() {
	m.cancel()
	m.mu.Lock()
	started := m.started
	for _, r := range m.runtimes {
		r.gate.SetAccepting(false, true)
	}
	m.mu.Unlock()
	if started {
		<-m.done
	}
}
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	s := Snapshot{Revision: m.revision, AppliedRevision: m.applied, RestartRequired: m.restartRequiredLocked(), Items: []Plugin{}}
	if m.store != nil {
		v := m.store.Snapshot()
		s.Writable = v.Writable
		s.DiskChanged = v.DiskChanged
		s.RestartRequired = s.RestartRequired || v.DiskChanged
	}
	for _, p := range m.desired.Plugins {
		v := Plugin{Plugin: pluginconfig.Identity(p.PluginID), Version: pluginconfig.Version(p.PluginID), SupportsMultipleInstances: pluginconfig.SupportsMultipleInstances(p.PluginID), ConfiguredEnabled: p.Enabled, StateMutable: true, Instances: []Instance{}}
		if p.PermissionsResolved != nil {
			v.MissingPermissions = p.PermissionsResolved.Clone().Missing
		}
		v.SettingsAvailable = pluginconfig.HasSettings(p.PluginID)
		for _, i := range p.Instances {
			if r := m.runtimes[i.InstanceID]; r != nil && r.hooks.PluginIdentity != nil {
				if identity := r.hooks.PluginIdentity(); identity != nil && identity.Validate(p.PluginID) == nil {
					v.Plugin = identity.Clone()
					break
				}
			}
		}
		verifiedVersion := false
		for _, i := range p.Instances {
			name := i.Name
			if v.Plugin != nil && (config.OnlinePlatform(p.PluginID) != "" || name == "" || name == i.InstanceID) {
				name = v.Plugin.Name
			}
			r := m.runtimes[i.InstanceID]
			if r != nil && !verifiedVersion && r.hooks.PluginVersion != nil {
				if version := r.hooks.PluginVersion(); pluginproto.ValidPluginVersion(version) {
					v.Version, verifiedVersion = version, true
				}
			}
			if r == nil {
				code := "RESTART_REQUIRED"
				v.Instances = append(v.Instances, Instance{PluginID: p.PluginID, InstanceID: i.InstanceID, Name: name, Role: pluginconfig.Role(p.PluginID), Capabilities: []string{}, ConfiguredEnabled: i.Enabled, RuntimeState: "disabled", Generation: 1, Reason: &code})
				continue
			}
			capabilities := []string{}
			if r.hooks.Capabilities != nil {
				capabilities = append(capabilities, r.hooks.Capabilities()...)
			}
			reason := r.reason
			if r.plugin.Enabled != p.Enabled || r.instance.Enabled != i.Enabled {
				code := "RESTART_REQUIRED"
				reason = &code
			} else if !r.plugin.Enabled && r.instance.Enabled {
				code := "PARENT_DISABLED"
				reason = &code
			}
			v.Instances = append(v.Instances, Instance{PluginID: p.PluginID, InstanceID: i.InstanceID, Name: name, Role: pluginconfig.Role(p.PluginID), Capabilities: capabilities, ConfiguredEnabled: i.Enabled, EffectiveEnabled: r.plugin.CanStart(r.instance), AcceptingNewWork: r.gate.Accepting(), RuntimeState: r.state, Generation: r.generation, ActiveLeases: r.gate.Active(), Reason: reason})
		}
		s.Items = append(s.Items, v)
	}
	s.Items = append(s.Items, m.storagePluginsLocked()...)
	s.Items = append(s.Items, m.builtinPluginsLocked()...)
	active := m.activeConfig()
	m.mu.Unlock()
	populateLocalReaderStatus(s.Items, active)
	return s
}

// 插件及资源提供者的开关在服务重启时统一应用。
func (m *Manager) restartRequiredLocked() bool {
	if !slices.Equal(m.desired.DisabledResourcePlugins, m.activeDisabledResources) {
		return true
	}
	for _, p := range m.desired.Plugins {
		for _, i := range p.Instances {
			r := m.runtimes[i.InstanceID]
			if r == nil || r.plugin.Enabled != p.Enabled || r.instance.Enabled != i.Enabled {
				return true
			}
		}
	}
	return false
}
func (m *Manager) Operation(ctx context.Context, owner, id string) (Operation, error) {
	if m.repo == nil {
		return Operation{}, domain.Fail("NOT_FOUND", "Plugin operation not found")
	}
	return m.repo.GetPluginOperation(ctx, owner, id)
}

func (m *Manager) Subscribe() (chan Event, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := make(chan Event, 1)
	m.subscribers[ch] = struct{}{}
	ch <- Event{Revision: m.revision, Sequence: m.sequence}
	return ch, func() { m.mu.Lock(); delete(m.subscribers, ch); m.mu.Unlock() }
}
func (m *Manager) publishLocked() {
	m.sequence++
	for ch := range m.subscribers {
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- Event{Revision: m.revision, Sequence: m.sequence}:
		default:
		}
	}
}
func (m *Manager) run() {
	defer close(m.done)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
			m.reconcile()
		}
	}
}
