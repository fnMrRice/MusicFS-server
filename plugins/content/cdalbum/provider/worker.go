// Package provider 实现 CD 专辑插件的抓轨目录来源。
package provider

import (
	"context"
	"io"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/internal/directory"
)

func Run(ctx context.Context, input io.ReadCloser, output io.WriteCloser) error {
	return directory.Run(ctx, input, output, cdalbum.Identity(), cdalbum.Configuration())
}
