package localfiles

import (
	"context"
	"io"

	"github.com/fnMrRice/MusicFS-server/plugins/internal/directory"
	"github.com/fnMrRice/MusicFS-server/plugins/source/directoryconfig"
)

func Run(ctx context.Context, input io.ReadCloser, output io.WriteCloser) error {
	return directory.Run(ctx, input, output, Identity(), directoryconfig.Configuration())
}
