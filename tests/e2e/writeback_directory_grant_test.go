package e2e_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/metadata/writebackhost"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func checkWriteBackDirectoryGrant(t *testing.T, c *client, dataRoot, music, other string, request writebackhost.Request) {
	t.Helper()
	read := map[string]string{"local": music, "read-only-policy": other}
	restore := func() { testkit.SetLocalMusicDirectories(t, dataRoot, read, map[string]string{"write-music": music}) }
	t.Cleanup(restore)
	name := filepath.Join(music, "synthetic.flac")
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	testkit.SetLocalMusicDirectories(t, dataRoot, read, map[string]string{"other-writer": other})
	if cap := writeBackCapability(t, c); !cap.Enabled || cap.Available {
		t.Fatalf("revoked write directory retained its capability: %+v", cap)
	}
	code, raw, _ := c.request(t, "POST", "/api/v1/writeback-jobs", request, "revoked-writer-directory")
	if code != 403 || !bytes.Contains(raw, []byte("ACCESS_DENIED")) {
		t.Fatalf("revoked write request: %d %s", code, raw)
	}
	if after, err := os.ReadFile(name); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("revoked writeback changed the source: %v", err)
	}
	restore()
	if cap := writeBackCapability(t, c); !cap.Available {
		t.Fatalf("restored write directory did not resume: %+v", cap)
	}
}
