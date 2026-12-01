package config

import (
	"maps"
	"slices"
	"strings"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

// MissingPermission 包含未满足的声明及已安装、但当前不能提供它的插件。
type MissingPermission struct {
	Permission string   `json:"permission"`
	Providers  []string `json:"providers"`
}

type PluginPermissions struct {
	Granted []string
	Missing []MissingPermission
}

func (p PluginPermissions) Clone() PluginPermissions {
	p.Granted = slices.Clone(p.Granted)
	p.Missing = slices.Clone(p.Missing)
	for i := range p.Missing {
		p.Missing[i].Providers = slices.Clone(p.Missing[i].Providers)
	}
	return p
}

type permissionEntry struct {
	enabled    bool
	permission pluginproto.PermissionDeclaration
	host       map[string]bool
}

func providedLeaves(nodes []pluginproto.PermissionNode, prefix string, visit func(string)) {
	for _, n := range nodes {
		path := prefix + n.Name
		if len(n.Children) == 0 {
			visit(path)
		} else {
			providedLeaves(n.Children, path+".", visit)
		}
	}
}

func candidateOffers(p Plugin, identity *pluginproto.PluginIdentity) bool {
	if !p.Enabled || !slices.ContainsFunc(p.Instances, func(i Instance) bool { return i.Enabled && !i.PendingConfiguration }) {
		return false
	}
	if len(identity.Permission.Provides) > 0 && !p.InProcess() {
		if _, err := p.LoadArtifact(); err != nil {
			return false
		}
	}
	return true
}

func hostGrants(p Plugin, identity *pluginproto.PluginIdentity) map[string]bool {
	grants := map[string]bool{"configuration.read": true, "database.read": true}
	if p.ExecutionMode() == "native" {
		grants["execution.native"] = true
	}
	if slices.Contains(identity.Types, "directory-source") {
		grants["database.write"] = true
	}
	for name, targets := range map[string][]string{"network.http": p.Network.HTTP, "network.websocket": p.Network.WebSocket, "network.tcp": p.Network.TCP, "network.udp": p.Network.UDP} {
		if len(targets) > 0 {
			grants[name] = true
		}
	}
	return grants
}

// 宿主专有权限只取决于当前实例的装配和部署授权；插件不能自行提供这些权限。
func hostPermissionName(name string) bool {
	return strings.HasPrefix(name, "configuration.") || strings.HasPrefix(name, "database.") ||
		strings.HasPrefix(name, "execution.") || strings.HasPrefix(name, "network.")
}

// ResolvePluginPermissions 汇总所有已安装提供者，再计算能按依赖关系启动的插件集合。
// 未启用、依赖缺失及只能循环自举的插件不为其他插件提供权限。
func ResolvePluginPermissions(c Config) map[string]PluginPermissions {
	entries := map[string]permissionEntry{}
	for _, p := range c.Plugins {
		identity := pluginconfig.Identity(p.PluginID)
		if identity == nil {
			continue
		}
		enabled := candidateOffers(p, identity)
		entries[p.PluginID] = permissionEntry{enabled, identity.Permission, hostGrants(p, identity)}
	}
	for _, reader := range resourceplugins.Builtins() {
		identity := reader.Identity()
		entries[identity.ID] = permissionEntry{c.ResourcePluginEnabled(identity.ID), identity.Permission, map[string]bool{"configuration.read": true, "database.read": true, "execution.native": true}}
	}
	installed := map[string][]string{}
	available := map[string]bool{}
	for id, entry := range entries {
		providedLeaves(entry.permission.Provides, "", func(name string) {
			if !hostPermissionName(name) {
				installed[name] = append(installed[name], id)
			}
		})
	}
	matches := func(req pluginproto.PermissionRequirement, permissions map[string]bool) bool {
		for name := range permissions {
			if req.Matches(name) {
				return true
			}
		}
		return false
	}
	ready := map[string]bool{}
	for {
		added := false
		for id, e := range entries {
			if ready[id] || !e.enabled {
				continue
			}
			missing := slices.ContainsFunc(e.permission.Requires, func(req pluginproto.PermissionRequirement) bool {
				return req.Required && !matches(req, e.host) && !matches(req, available)
			})
			if missing {
				continue
			}
			ready[id], added = true, true
			providedLeaves(e.permission.Provides, "", func(name string) {
				if !hostPermissionName(name) {
					available[name] = true
				}
			})
		}
		if !added {
			break
		}
	}
	result := map[string]PluginPermissions{}
	for id, entry := range entries {
		grants := map[string]bool{"configuration.read": true, "database.read": true}
		if entry.host["execution.native"] {
			grants["execution.native"] = true
		}
		var missing []MissingPermission
		for _, req := range entry.permission.Requires {
			found := false
			for _, pool := range []map[string]bool{entry.host, available} {
				for name := range pool {
					if req.Matches(name) {
						grants[name] = true
						found = true
					}
				}
			}
			if req.Required && !found {
				providers := map[string]bool{}
				for name, ids := range installed {
					if req.Matches(name) {
						for _, provider := range ids {
							providers[provider] = true
						}
					}
				}
				ids := append([]string{}, slices.Sorted(maps.Keys(providers))...)
				missing = append(missing, MissingPermission{req.Name, ids})
			}
		}
		result[id] = PluginPermissions{slices.Sorted(maps.Keys(grants)), missing}
	}
	return result
}

func (c *Config) BindPluginPermissions() map[string]PluginPermissions {
	resolved := ResolvePluginPermissions(*c)
	for n := range c.Plugins {
		p := &c.Plugins[n]
		if permissions, ok := resolved[p.PluginID]; ok {
			p.PermissionsResolved = &permissions
		}
	}
	return resolved
}

func (c Config) ResourcePluginEnabled(id string) bool {
	return !slices.Contains(c.DisabledResourcePlugins, id)
}

func ResourcePlugin(id string) bool {
	return slices.ContainsFunc(resourceplugins.Builtins(), func(p resourceplugins.Builtin) bool { return p.Descriptor().ID == id })
}
