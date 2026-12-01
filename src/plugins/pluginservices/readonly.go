// Package pluginservices 提供按插件实例绑定的基础宿主服务。
package pluginservices

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
)

// ReadOnly 的身份与设置来自宿主装配，调用参数不能更换实例。
type ReadOnly struct {
	Network                            extensionnet.Policy
	Files                              *local.FileService
	Granted                            []string
	Values                             ValueReader
	PluginID, InstanceID, DatabasePath string
	DatabaseBackend                    plugindb.BackendConfig
	Settings                           json.RawMessage
}

func (r ReadOnly) runtime() (pluginproto.Runtime, error) {
	var resolved [][]string
	if r.Granted != nil {
		resolved = append(resolved, r.Granted)
	}
	return Resolve(pluginconfig.Identity(r.PluginID), nil, r.Network, resolved...)
}

func (r ReadOnly) Handle(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if permission := FilePermission(method, raw); permission != "" {
		if r.Files == nil {
			return nil, pluginproto.Failure("ACCESS_DENIED", "File service is unavailable")
		}
		rt, err := r.runtime()
		if err != nil || !rt.Permission[permission].Granted {
			return nil, pluginproto.Failure("ACCESS_DENIED", "Plugin permission is not granted")
		}
		return r.Files.Handle(ctx, method, raw)
	}
	switch method {
	case "host.runtime.get":
		if !params(raw, new(struct{})) {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Expected empty runtime query")
		}
		rt, err := r.runtime()
		if err != nil {
			return nil, err
		}
		if r.Files != nil && r.Files.Scopes != nil {
			rt = WithScopes(rt, r.Files.Scopes(ctx))
		}
		return WithValues(ctx, rt, r.Values)
	case "host.config.get":
		if !params(raw, new(struct{})) {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Expected empty configuration query")
		}
		preference, configuration := map[string]any{}, map[string]any{}
		if r.Values != nil {
			var err error
			preference, configuration, err = r.Values(ctx)
			if err != nil {
				return nil, pluginproto.Failure("TEMPORARY_FAILURE", "Plugin configuration unavailable")
			}
		}
		instance := r.Settings
		if len(instance) == 0 {
			instance = json.RawMessage(`{}`)
		}
		return struct {
			Instance      json.RawMessage `json:"instance"`
			Preference    map[string]any  `json:"preference"`
			Configuration map[string]any  `json:"configuration"`
		}{instance, preference, configuration}, nil
	case "host.database.get":
		var query struct {
			Key string `json:"key"`
		}
		if !params(raw, &query) || query.Key == "" || len(query.Key) > 80 {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid plugin database key")
		}
		if plugindb.HostKey(query.Key) {
			return nil, pluginproto.Failure("ACCESS_DENIED", "Protected database key")
		}
		if r.PluginID == "" || r.InstanceID == "" || r.DatabasePath == "" {
			return nil, pluginproto.Failure("ACCESS_DENIED", "Missing plugin database scope")
		}
		value, err := plugindb.ReadBackend(ctx, r.DatabaseBackend, r.DatabasePath, r.PluginID, r.InstanceID, query.Key)
		if err != nil {
			return nil, pluginproto.Failure(pluginproto.ErrorCode(err), "Plugin database read failed")
		}
		return value, nil
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "Unknown plugin host service")
	}
}

func params(raw json.RawMessage, v any) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
