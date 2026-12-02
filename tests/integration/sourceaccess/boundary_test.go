package sourceaccess_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

func TestDirectoryBoundaryRejectsSiblingAndEscapingLink(t *testing.T) {
	parent := t.TempDir()
	inside, outside := filepath.Join(parent, "music"), t.TempDir()
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	access, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: "music", Path: inside, Boundary: parent}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "track.wav"), []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Inspect("music", "track.wav"); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: "outside", Path: outside, Boundary: parent}}); err == nil {
		t.Fatal("accepted a directory outside deployment boundary")
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if _, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: "escape", Path: link, Boundary: parent}}); err == nil {
		t.Fatal("followed a link outside deployment boundary")
	}
}

func TestResourceListingDoesNotFollowDirectoryAliases(t *testing.T) {
	dir := t.TempDir()
	music := filepath.Join(dir, "music")
	if err := os.Mkdir(music, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(music, alias); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("directory symlink unavailable: %v", err)
		}
		if output, err := exec.Command("cmd", "/c", "mklink", "/J", alias, music).CombinedOutput(); err != nil {
			t.Skipf("directory junction unavailable: %v: %s", err, output)
		}
	}
	a, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: "local", Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	scope := pluginproto.ScanScope{RootID: "local", RootIdentity: a.Roots()[0].ExpectedIdentity, Recursive: true}
	page, err := a.ListResources(t.Context(), scope, ".", "all", 0, 10)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Name != "music" {
		t.Fatalf("directory listing=%+v err=%v", page, err)
	}
	if _, err := a.ListResources(t.Context(), scope, "alias", "all", 0, 10); pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
		t.Fatalf("listed a linked directory: %v", err)
	}
}

func TestLocalReaderIndexedOpenRequiresRegularFile(t *testing.T) {
	dir := t.TempDir()
	access, err := sourceaccess.New([]sourceaccess.RootConfig{{
		ID: "music", Path: dir, OpenLocal: func() (*os.Root, error) { return os.OpenRoot(dir) },
	}})
	if err != nil {
		t.Fatal(err)
	}
	checkDenied := func(t *testing.T, name string) {
		t.Helper()
		scope := sourceaccess.Scope{UserID: "owner", InstanceID: "cd", TaskID: "playback"}
		handle, err := access.OpenIndexed(t.Context(), scope, "music", name, "indexed-version")
		if handle != nil {
			handle.Close()
		}
		if pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
			t.Fatalf("unexpected indexed open error for %s: %v", name, err)
		}
	}
	t.Run("directory", func(t *testing.T) {
		if err := os.Mkdir(filepath.Join(dir, "directory.wav"), 0700); err != nil {
			t.Fatal(err)
		}
		checkDenied(t, "directory.wav")
	})
	t.Run("symbolic link", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "original.wav"), []byte("audio"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("original.wav", filepath.Join(dir, "indexed.wav")); err != nil {
			t.Skipf("file symbolic links unavailable: %v", err)
		}
		checkDenied(t, "indexed.wav")
	})
}
