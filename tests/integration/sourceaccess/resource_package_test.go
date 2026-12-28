package sourceaccess_test

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type packageReader struct {
	resourceFixture
	readBytes map[string]int
	onRead    func(string)
}

type packageRoot struct {
	resource.Root
	reader *packageReader
}

func (r *packageReader) OpenRoot(ctx context.Context, loc resource.Location, dir string) (resource.Root, error) {
	root, err := r.resourceFixture.OpenRoot(ctx, loc, dir)
	if err != nil {
		return nil, err
	}
	return packageRoot{root, r}, nil
}

func (r packageRoot) Identity() string { return r.reader.identity }

func (r packageRoot) Stat(name string) (fs.FileInfo, error) { return fs.Stat(r.Root, name) }

func (r packageRoot) Open(name string) (fs.File, error) {
	f, err := r.Root.Open(name)
	if err != nil {
		return nil, err
	}
	if _, ok := f.(fs.ReadDirFile); ok {
		return f, nil
	}
	return &packageReadFile{f, r.reader, name}, nil
}

type packageReadFile struct {
	fs.File
	reader *packageReader
	name   string
}

func (f *packageReadFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	if n > 0 {
		f.reader.readBytes[f.name] += n
		if f.reader.onRead != nil {
			f.reader.onRead(f.name)
		}
	}
	return n, err
}

func TestRemotePackageBrowseMetadataAndContent(t *testing.T) {
	const track = "CD/Disc 1/track.bin"
	const cue = "CD/Disc 1/album.cue"
	reader := &packageReader{
		resourceFixture: resourceFixture{identity: "share", files: fstest.MapFS{
			"albums/" + track:             {Data: packageWave()},
			"albums/" + cue:               {Data: []byte("TITLE \"A\"")},
			"albums/CD/front.png":         {Data: []byte("\x89PNG\r\n\x1a\n")},
			"albums/CD/empty":             {Mode: fs.ModeDir | 0555},
			"albums/CD/.private/disc.log": {Data: []byte("private")},
			"albums/CD/skip/.nomedia":     {},
			"albums/CD/skip/disc.log":     {Data: []byte("skip")},
			"albums/CD/other/disc.log":    {Data: []byte("excluded")},
		}},
		readBytes: map[string]int{},
	}
	a, err := sourceaccess.NewContext(t.Context(), []sourceaccess.RootConfig{{
		ID: "music", Reader: reader, Subdirectory: "albums",
		Location: resource.Location{ID: "nas", Protocol: "smb", Host: "example.test", Root: "music"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	options := pluginproto.ImportOptions{RespectNoMedia: true, SkipHidden: true, ExcludePatterns: []string{"CD/other"}}
	dirs, err := a.PackageDirectories(t.Context(), "music", "CD", options)
	if err != nil || len(dirs.Directories) != 2 || dirs.Directories[0].Path != "CD/Disc 1" || dirs.Directories[1].Name != "empty" || len(reader.readBytes) != 0 {
		t.Fatalf("directory listing = %+v, reads = %v, err = %v", dirs, reader.readBytes, err)
	}
	filter := func(name string, size int64, _ bool) bool { return path.Ext(name) == ".cue" && size == 9 }
	meta, err := a.PackageMetadataSnapshot(t.Context(), "music", "CD", options, filter)
	if err != nil || len(meta.Entries) != 4 || meta.Entries[2].Path != "Disc 1/album.cue" || meta.Entries[2].AttachmentKind != "text" {
		t.Fatalf("metadata tree = %+v, err = %v", meta, err)
	}
	if len(reader.readBytes) != 1 || reader.readBytes[cue] != 9 {
		t.Fatalf("unexpected file content reads during metadata selection: %v", reader.readBytes)
	}
	tree, err := a.PackageSnapshot(t.Context(), "music", "CD", options)
	if err != nil || len(tree.Entries) != 6 || tree.RootIdentity == "" || tree.Signature == "" {
		t.Fatalf("full tree = %+v, err = %v", tree, err)
	}
	audio := tree.Entries[3]
	if audio.Kind != "audio" || audio.Entry.RelativePath != track || audio.SizeBytes != int64(len(packageWave())) || tree.Entries[5].AttachmentKind != "image" {
		t.Fatalf("unexpected audio or attachment = %+v", tree.Entries)
	}
	if reader.readBytes[track] != len(packageWave()) || len(reader.readBytes) != 3 {
		t.Fatalf("unexpected file content reads during full snapshot: %v", reader.readBytes)
	}
	again, err := a.PackageSnapshot(t.Context(), "music", "CD", options)
	if err != nil || again.Signature != tree.Signature {
		t.Fatalf("unchanged package got version %q, err = %v", again.Signature, err)
	}
	reader.files["albums/"+track].Data[len(packageWave())-1]++
	changed, err := a.PackageSnapshot(t.Context(), "music", "CD", options)
	if err != nil || changed.Signature == tree.Signature || changed.Entries[3].Version == audio.Version {
		t.Fatalf("same-size track replacement got version %q, err = %v", changed.Signature, err)
	}
	_, err = a.PackageMetadataSnapshot(t.Context(), "music", "CD/skip", options, filter)
	packageErrorCode(t, err, "ACCESS_DENIED")
	reader.onRead = func(name string) {
		reader.files["albums/CD/new"] = &fstest.MapFile{}
		reader.onRead = nil
	}
	_, err = a.PackageMetadataSnapshot(t.Context(), "music", "CD", options, filter)
	packageErrorCode(t, err, "RESOURCE_CHANGED")
	reader.identity = "replaced-share"
	_, err = a.PackageDirectories(t.Context(), "music", "CD", options)
	if err == nil || !strings.HasPrefix(err.Error(), "RESOURCE_CHANGED") {
		t.Fatalf("replaced share accepted: %v", err)
	}
}
