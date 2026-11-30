package sourceaccess_test

import (
	"context"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type resourceFixture struct {
	files    fstest.MapFS
	identity string
}

type fixtureRoot struct {
	fs.FS
	identity string
}

func (r fixtureRoot) Close() error                                { return nil }
func (r fixtureRoot) Identity() string                            { return r.identity }
func (*resourceFixture) ValidateLocation(resource.Location) error { return nil }
func (*resourceFixture) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "test.reader", Protocols: []string{"smb"}}
}
func (m *resourceFixture) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if loc.Protocol != "smb" || loc.Root != "music" || subdir != "albums" {
		return nil, fs.ErrPermission
	}
	selected, err := fs.Sub(m.files, subdir)
	return fixtureRoot{selected, m.identity}, err
}

func TestResourceReaderScanResolveAndPlayback(t *testing.T) {
	const track = "disc/track.mp3"
	reader := &resourceFixture{identity: "share-1", files: fstest.MapFS{
		"albums/" + track:           {Data: []byte("ID3original")},
		"albums/disc/info.txt":      {Data: []byte("album notes")},
		"albums/hidden/.nomedia":    {},
		"albums/hidden/skipped.mp3": {Data: []byte("ignored")},
		"albums/.private/track.mp3": {Data: []byte("hidden")},
		"private/other-library.mp3": {Data: []byte("outside")},
	}}
	cfg := sourceaccess.RootConfig{ID: "music", Reader: reader, Subdirectory: "albums",
		Location: resource.Location{ID: "nas", Protocol: "smb", Host: "example.test", Root: "music"}}
	ctx := context.Background()
	a, err := sourceaccess.NewContext(ctx, []sourceaccess.RootConfig{cfg})
	if err != nil {
		t.Fatal(err)
	}
	cfg = a.Roots()[0]
	scan := pluginproto.ScanScope{RootID: cfg.ID, RootIdentity: cfg.ExpectedIdentity, Recursive: true, RespectNoMedia: true, SkipHidden: true}
	dirs, err := a.ListResources(ctx, scan, ".", "directory", 0, 10)
	if err != nil || len(dirs.Entries) != 1 || dirs.Entries[0].Name != "disc" {
		t.Fatalf("remote directory listing=%+v err=%v", dirs, err)
	}
	files, err := a.ListResources(ctx, scan, "disc", "file", 0, 10)
	if err != nil || len(files.Entries) != 2 || files.Entries[0].Name != "info.txt" || files.Entries[0].Kind != "file" {
		t.Fatalf("remote file listing=%+v err=%v", files, err)
	}
	items, identity, issues, excluded, err := a.EntriesWithExclusions(ctx, scan)
	if err != nil || len(issues) != 0 || len(excluded) != 1 || excluded[0] != "hidden" || len(items) != 1 || items[0].RelativePath != track || identity != cfg.ExpectedIdentity {
		t.Fatalf("scan items=%v identity=%s issues=%v excluded=%v err=%v", items, identity, issues, excluded, err)
	}
	scope := sourceaccess.Scope{InstanceID: "instance", UserID: "user", TaskID: "play"}
	ref, err := a.RegisterContext(ctx, scope, cfg.ID, track, items[0].ObservedVersion, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.Open(ctx, scope, ref.ResourceRef)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	fileName := h.Name()
	if h.Entry.FileIdentity != items[0].FileIdentity || h.Entry.ObservedVersion != items[0].ObservedVersion {
		t.Fatal("snapshot replaced the source identity or observed version")
	}
	reader.files["albums/"+track].Data = []byte("ID3replaced")
	body, err := io.ReadAll(h)
	if err != nil || string(body) != "ID3original" {
		t.Fatalf("snapshot=%s err=%v", body, err)
	}
	if err := h.VerifyIndexedVersion(); err != nil {
		t.Fatalf("verified snapshot changed after the remote file was replaced: %v", err)
	}
	if _, err := h.Stable(ctx); err == nil {
		t.Fatal("remote snapshot promised stable protection of its source")
	}
	if _, err := a.OpenIndexed(ctx, scope, cfg.ID, track, items[0].ObservedVersion); err == nil {
		t.Fatal("opened changed bytes under the original version")
	}
	if _, err := a.Inspect(cfg.ID, "../private/other-library.mp3"); err == nil {
		t.Fatal("accepted a path outside the granted subtree")
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fileName); !os.IsNotExist(err) {
		t.Fatal("snapshot was not removed on close")
	}
	reader.identity = "different-share"
	if _, _, _, err := a.Entries(ctx, scan); err == nil {
		t.Fatal("accepted a replacement share")
	}
}

func TestResourceReaderCancellationAndMissingPlugin(t *testing.T) {
	reader := &resourceFixture{identity: "share", files: fstest.MapFS{"albums/song.mp3": {Data: []byte("audio")}}}
	cfg := sourceaccess.RootConfig{ID: "music", Reader: reader, Subdirectory: "albums",
		Location: resource.Location{ID: "nas", Protocol: "smb", Host: "example.test", Root: "music"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, err := sourceaccess.NewContext(ctx, []sourceaccess.RootConfig{cfg})
	if err != nil {
		t.Fatal(err)
	}
	item, err := a.Inspect("music", "song.mp3")
	if err != nil {
		t.Fatal(err)
	}
	handle, err := a.OpenIndexed(ctx, sourceaccess.Scope{UserID: "u", InstanceID: "i", TaskID: "task"}, "music", item.RelativePath, item.ObservedVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	name := handle.Name()
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("canceled snapshot remained on disk")
		}
		time.Sleep(time.Millisecond)
	}
	cfg.Reader, cfg.Path = nil, t.TempDir()
	if _, err := sourceaccess.New([]sourceaccess.RootConfig{cfg}); err == nil {
		t.Fatal("unavailable reader fell back to a local directory")
	}
}

func TestRemotePackageFileBindsAttachmentVersionAndHonorsSourcePolicy(t *testing.T) {
	const name = "Disc 1/album.cue"
	const original = "TITLE \"A\""
	reader := &resourceFixture{identity: "share", files: fstest.MapFS{
		"albums/" + name: {Data: []byte(original)},
	}}
	cfg := sourceaccess.RootConfig{ID: "music", Reader: reader, Subdirectory: "albums",
		Location: resource.Location{ID: "nas", Protocol: "smb", Host: "example.test", Root: "music"}}
	a, err := sourceaccess.NewContext(t.Context(), []sourceaccess.RootConfig{cfg})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := a.Inspect("music", name)
	if err != nil {
		t.Fatal(err)
	}
	scope := sourceaccess.Scope{UserID: "owner", InstanceID: "cd", TaskID: "attachment"}
	options := pluginproto.ImportOptions{RespectNoMedia: true}
	open := func() (*sourceaccess.Handle, error) {
		return a.OpenPackageFile(t.Context(), scope, "music", name, entry.ObservedVersion, options)
	}
	h, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	reader.files["albums/"+name].Data = []byte("TITLE \"B\"")
	body, err := io.ReadAll(io.NewSectionReader(h, 0, entry.SizeBytes))
	if err != nil || string(body) != original {
		t.Fatalf("attachment snapshot = %q, err = %v", body, err)
	}
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Stable(t.Context()); err == nil {
		t.Fatal("remote attachment promised protection of the source file")
	}
	if reopened, err := open(); err == nil {
		reopened.Close()
		t.Fatal("accepted replacement attachment under the imported version")
	} else if !strings.HasPrefix(err.Error(), "RESOURCE_CHANGED") {
		t.Fatal(err)
	}
	reader.files["albums/"+name].Data = []byte(original)
	reader.files["albums/Disc 1/.nomedia"] = &fstest.MapFile{}
	if reopened, err := open(); err == nil {
		reopened.Close()
		t.Fatal("opened an attachment after its directory became excluded")
	} else {
		packageErrorCode(t, err, "ACCESS_DENIED")
	}
}
