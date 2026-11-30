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
