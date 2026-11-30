package testkit

import (
	"context"
	"github.com/fnMrRice/MusicFS-server/plugins/source/online/internal/policies"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
)

// MediaGrant 为直接运行的来源测试显式授权对应平台的 CDN。
func MediaGrant(ctx context.Context, platform string) context.Context {
	return provider.WithMediaOriginGrant(ctx, func(_ context.Context, origin string) error {
		_, err := policies.AudioURL(platform, origin)
		return err
	})
}
