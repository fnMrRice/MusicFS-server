package pluginhost

import (
	"context"
	"encoding/json"

	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// 每次打开和跳转都核对宿主已授权的音频任务与平台固定的 HTTPS 源站。
func (w *OnlineWorker) authorizeResource(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method != "host.resource.authorizeHTTP" {
		if w.config.HostServices != nil {
			return w.config.HostServices(ctx, method, raw)
		}
		return nil, pluginproto.Failure("UNSUPPORTED", "Unknown resource method")
	}
	if w.config.HTTPFilesDisabled {
		return nil, pluginproto.Failure("ACCESS_DENIED", "HTTP file provider is disabled")
	}
	var r pluginproto.OnlineResourceOrigin
	if pluginproto.DecodeOnline(raw, &r) != nil {
		return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid resource grant")
	}
	active, ok := w.audioGrants.Load(r.Context)
	if !ok || ctx.Err() != nil || active.(context.Context).Err() != nil || !onlineplugins.AllowsAudioOrigin(w.config.Platform, r.Origin) {
		return nil, pluginproto.Failure("ACCESS_DENIED", "Resource origin is outside the playback grant")
	}
	return struct{}{}, nil
}
