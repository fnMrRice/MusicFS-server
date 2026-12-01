package pluginhost

import (
	"context"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
)

func (w *Worker) requestPermission(ctx context.Context, raw json.RawMessage) (any, error) {
	var q struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
		Target   string `json:"target"`
	}
	if pluginproto.DecodeOnline(raw, &q) != nil {
		return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid permission request")
	}
	if q.Name != "" {
		req := pluginproto.PermissionRequirement{Name: q.Name}
		if q.Protocol != "" || q.Target != "" || !req.Matches(q.Name) {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Expected a concrete permission")
		}
		granted := w.runtime.Permission[q.Name].Granted
		if !granted {
			w.network.RecordRequest(ctx, q.Name, "")
		}
		return map[string]bool{"granted": granted}, nil
	}
	if !w.runtime.Permission["network."+q.Protocol].Granted {
		// 仍由转发器规范化目标并记录申请，但未声明的权限始终返回未授权。
		if _, err := w.network.Handle(ctx, "host.permissions.request", raw); err != nil {
			return nil, err
		}
		return map[string]bool{"granted": false}, nil
	}
	return w.network.Handle(ctx, "host.permissions.request", raw)
}

// 宿主方法先经过清单授权，再由目录任务或网络转发器检查具体目标。
func hostPermission(method string, raw json.RawMessage) string {
	if permission := pluginservices.FilePermission(method, raw); permission != "" {
		return permission
	}
	switch method {
	case "host.config.get":
		return "configuration.read"
	case "host.database.get", "host.state.get":
		return "database.read"
	case "host.database.compareAndSet", "host.state.compareAndSet":
		return "database.write"
	case "host.entries", "host.resource.list":
		return "resource.directory.list"
	case "host.resource":
		return "resource.file.read"
	case "host.http.request":
		return "network.http"
	case "host.socket.open":
		var q struct{ Protocol string }
		if json.Unmarshal(raw, &q) == nil {
			return "network." + q.Protocol
		}
	}
	return ""
}
