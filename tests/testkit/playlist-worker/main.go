// This synthetic playlist worker is built only by tests, never by release scripts.
package main

import (
	"context"
	"os"

	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func main() {
	_ = onlineplugins.Serve(context.Background(), online.Netease, os.Stdin, os.Stdout, &testkit.PlaylistTransport{})
}
