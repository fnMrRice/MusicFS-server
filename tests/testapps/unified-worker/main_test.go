package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

type protocolOutput struct{ bytes.Buffer }

func (*protocolOutput) Close() error { return nil }

func TestInvalidSelectionDoesNotPolluteProtocolOutput(t *testing.T) {
	for _, args := range [][]string{nil, {"--plugin", "unknown"}, {"--plugin", "local", "extra"}, {"--plugin=netease", "--plugin=qqmusic"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout protocolOutput
			var stderr bytes.Buffer
			if status := run(args, io.NopCloser(strings.NewReader("")), &stdout, &stderr); status != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("invalid selector status %d, stderr %q", status, stderr.String())
			}
		})
	}
}
