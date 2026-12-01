package pluginservices

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// WithScopes 仅附加已批准权限的逻辑目标，保持原运行时可以安全复用。
func WithScopes(rt pluginproto.Runtime, scopes map[string][]string) pluginproto.Runtime {
	rt.Permission = maps.Clone(rt.Permission)
	for name, ids := range scopes {
		grant, ok := rt.Permission[name]
		if !ok || !grant.Granted {
			continue
		}
		grant.Scope = append(slices.Clone(grant.Scope), ids...)
		slices.Sort(grant.Scope)
		grant.Scope = slices.Compact(grant.Scope)
		rt.Permission[name] = grant
	}
	return rt
}

// FilePermission 在目录沙箱和其他受管插件中按同一规则区分只读配置与普通目录。
func FilePermission(method string, raw json.RawMessage) string {
	switch method {
	case "host.file.write":
		return "resource.file.write"
	case "host.file.read", "host.file.list":
		var file struct {
			RootID string `json:"rootId"`
		}
		if json.Unmarshal(raw, &file) == nil && (file.RootID == "config" || file.RootID == "serverConfig") {
			return "configuration.read"
		}
		if method == "host.file.read" {
			return "resource.file.read"
		}
		return "resource.directory.list"
	}
	return ""
}
