package localfiles

import (
	"context"
	"io"

	"github.com/fnMrRice/MusicFS-server/plugins/internal/directory"
)

func Run(ctx context.Context, input io.ReadCloser, output io.WriteCloser) error {
	return directory.Run(ctx, input, output, "musicfs.plugin.source.localfiles")
}
