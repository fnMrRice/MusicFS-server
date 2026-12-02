package pluginservices

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

type ValueReader func(context.Context) (map[string]any, map[string]any, error)

// Resolve 计算具体授权。插件声明只限制可申请的能力，目标范围取自宿主。
func Resolve(identity *pluginproto.PluginIdentity, roots []string, network extensionnet.Policy, resolved ...[]string) (pluginproto.Runtime, error) {
	rt := pluginproto.Runtime{Permission: map[string]pluginproto.PermissionGrant{}, Preference: map[string]any{}, Configuration: map[string]any{}}
	if identity == nil {
		return rt, pluginproto.Failure("PROTOCOL_MISMATCH", "Missing registered plugin identity")
	}
	rt.Execution = identity.Execution
	available := map[string]pluginproto.PermissionGrant{"configuration.read": {Granted: true}, "database.read": {Granted: true}}
	if identity.Execution == "native" {
		available["execution.native"] = pluginproto.PermissionGrant{Granted: true}
	}
	if pluginconfig.SupportsDirectories(identity.ID) {
		for _, capability := range []string{"resource.directory.list", "resource.file.read"} {
			available[capability] = pluginproto.PermissionGrant{Granted: true, Scope: roots}
		}
		available["database.write"] = pluginproto.PermissionGrant{Granted: true}
	}
	for name, targets := range map[string][]string{"network.http": network.HTTP, "network.websocket": network.WebSocket, "network.tcp": network.TCP, "network.udp": network.UDP} {
		available[name] = pluginproto.PermissionGrant{Granted: len(targets) > 0, Scope: targets}
	}
	if len(resolved) > 0 {
		for name, grant := range available {
			grant.Granted = grant.Granted && slices.Contains(resolved[0], name)
			if !grant.Granted {
				grant.Scope = nil
			}
			available[name] = grant
		}
		for _, name := range resolved[0] {
			if _, known := available[name]; !known {
				available[name] = pluginproto.PermissionGrant{Granted: true}
			}
		}
		if identity.Execution == "native" {
			available["execution.native"] = pluginproto.PermissionGrant{Granted: true}
		}
	}
	for name, grant := range available {
		if identity.Permission.Requests(name) || name == "execution.native" {
			rt.Permission[name] = grant
		}
	}
	var missing bool
	for _, req := range identity.Permission.Requires {
		granted := false
		for name, grant := range available {
			if req.Matches(name) && grant.Granted {
				granted = true
				break
			}
		}
		if !granted {
			rt.Permission[req.Name] = pluginproto.PermissionGrant{}
			if req.Required {
				missing = true
			}
		}
	}
	for _, field := range identity.Preference {
		v, _ := field.NormalizeValue(field.Default)
		rt.Preference[field.ID] = v
	}
	for _, field := range identity.Configuration {
		v, _ := field.NormalizeValue(field.Default)
		rt.Configuration[field.ID] = v
	}
	if missing {
		return rt, pluginproto.Failure("ACCESS_DENIED", "Required plugin permission is unavailable")
	}
	return rt, nil
}

func WithValues(ctx context.Context, rt pluginproto.Runtime, read ValueReader) (pluginproto.Runtime, error) {
	if read == nil {
		return rt, nil
	}
	preferences, configuration, err := read(ctx)
	if err != nil {
		return rt, err
	}
	if preferences != nil {
		rt.Preference = preferences
	}
	if configuration != nil {
		rt.Configuration = configuration
	}
	return rt, nil
}

// Activate 先使用宿主装配提供的值，独立启动的可信适配使用自己的默认声明。
func Activate(ctx context.Context, peer *pluginproto.Peer, identity *pluginproto.PluginIdentity, host pluginproto.Handler) error {
	if host != nil {
		v, err := host(ctx, "host.runtime.get", json.RawMessage("{}"))
		if err != nil {
			return err
		}
		rt, ok := v.(pluginproto.Runtime)
		if !ok {
			return pluginproto.Failure("PROTOCOL_MISMATCH", "Invalid host runtime context")
		}
		return peer.Activate(ctx, rt)
	}
	rt, err := Resolve(identity, nil, extensionnet.Policy{})
	if err != nil {
		return err
	}
	return peer.Activate(ctx, rt)
}
