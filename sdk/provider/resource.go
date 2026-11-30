package provider

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

type mediaGrantKey struct{}

// WithMediaOriginGrant 将可信装配提供的源站授权绑定到一次文件读取。
func WithMediaOriginGrant(ctx context.Context, authorize func(context.Context, string) error) context.Context {
	return context.WithValue(ctx, mediaGrantKey{}, authorize)
}

func AuthorizeMediaOrigin(ctx context.Context, origin string) error {
	grant, _ := ctx.Value(mediaGrantKey{}).(func(context.Context, string) error)
	if grant == nil {
		return pluginproto.Failure("ACCESS_DENIED", "A playback grant is required")
	}
	return grant(ctx, origin)
}
