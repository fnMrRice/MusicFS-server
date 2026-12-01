package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
)

func (w *Worker) database(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var r pluginproto.StateRequest
	if json.Unmarshal(raw, &r) != nil {
		return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid database request")
	}
	// 宿主保留的原始记录可能含部署路径，只经配置接口提供当前插件的可见值。
	if plugindb.HostKey(r.Key) {
		return nil, pluginproto.Failure("ACCESS_DENIED", "Protected database key")
	}
	path := w.config.DatabasePath
	if path == "" {
		path = filepath.Join(w.config.StateDir, "plugin-config.sqlite")
	}
	db, err := plugindb.OpenBackend(ctx, w.config.DatabaseBackend, path, w.config.PluginID, w.config.InstanceID)
	if err != nil {
		return nil, pluginproto.Failure("TEMPORARY_FAILURE", "Plugin database is unavailable")
	}
	defer db.Close()
	var value pluginproto.StateValue
	if method == "host.database.get" {
		value, err = db.Get(ctx, r.Key)
	} else {
		value, err = db.CompareAndSet(ctx, r)
	}
	if err != nil {
		var detail *domain.Error
		if errors.As(err, &detail) {
			code := detail.Code
			if code == "PRECONDITION_FAILED" {
				code = "RESOURCE_CHANGED"
			}
			return nil, pluginproto.Failure(code, "Plugin database request failed")
		}
		return nil, pluginproto.Failure("TEMPORARY_FAILURE", "Plugin database request failed")
	}
	return value, nil
}
