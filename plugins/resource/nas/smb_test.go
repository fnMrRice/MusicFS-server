package nas

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/smbfixture"
)

func TestSMBReadsGrantedSubtree(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"music", "music/junction", "music/files", "music/files/covers"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "music", "track.flac"), []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "music", "junction", "file"), []byte("restricted"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"notes.txt": "liner notes", "empty.bin": ""} {
		if err := os.WriteFile(filepath.Join(dir, "music", "files", name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	loc := smbfixture.Start(t, dir)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	root, err := (Plugin{}).OpenRoot(ctx, loc, "music")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if root.(interface{ Identity() string }).Identity() == "" {
		t.Fatal("missing root identity")
	}
	body, err := fs.ReadFile(root, "track.flac")
	if err != nil || string(body) != "audio" {
		t.Fatalf("read = %q, %v", body, err)
	}
	directory, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	rd := directory.(fs.ReadDirFile)
	for range 3 {
		page, err := rd.ReadDir(1)
		if err != nil || len(page) != 1 {
			t.Fatalf("directory page = %v, %v", page, err)
		}
	}
	if _, err := rd.ReadDir(1); !errors.Is(err, io.EOF) {
		t.Fatalf("end of directory = %v", err)
	}
	checkNASListing(t, ctx, root)
	for _, name := range []string{"../outside", "other\\track", "track.flac:extra", "junction/file"} {
		if f, err := root.Open(name); err == nil {
			f.Close()
			t.Fatalf("accepted invalid path %q", name)
		}
	}
	cancel()
	if _, err := root.Open("track.flac"); !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel = %v", err)
	}
}

func TestSMBRejectsUnboundShare(t *testing.T) {
	for _, name := range []string{".", "one/two", "IPC$", `one\two`, "C:", "share.", "*.share"} {
		if _, err := (Plugin{}).OpenRoot(t.Context(), resource.Location{Protocol: "smb", Host: "127.0.0.1", Root: name}, "."); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("share %q: %v", name, err)
		}
	}
}
