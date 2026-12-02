package config_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"go.yaml.in/yaml/v3"
)

func TestResourceLocationGrants(t *testing.T) {
	doc, overrides := directoryDocument(t, fixtureDirectorySource, "")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Albums"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Albums", "song"), []byte("track"), 0600); err != nil {
		t.Fatal(err)
	}
	const permission = "        permissions: {readDirectories: ['resource://music/Albums']}\n"
	raw := string(doc.Raw) + permission + fmt.Sprintf("resourceLocations:\n  - {id: music, protocol: file, root: %q}\n", filepath.ToSlash(root))
	loaded, err := config.ParseDocument([]byte(raw), doc.Path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	i := loaded.Config.Plugins[0].Instances[0]
	dir, err := config.OpenDirectory(context.Background(), i, "resource://music/Albums")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	content, err := fs.ReadFile(dir, "song")
	if err != nil || string(content) != "track" {
		t.Fatalf("read %q: %v", content, err)
	}
	for _, outside := range []string{root, "resource://music", "resource://music/AlbumsOther", "resource://music/Albums/../Private", "resource://other/Albums"} {
		if got, err := config.OpenDirectory(context.Background(), i, outside); err == nil {
			got.Close()
			t.Fatalf("unexpected grant for %s", outside)
		}
	}
	raw = strings.Replace(raw, "resource://music/Albums", "resource://missing", 1)
	if _, err := config.ParseDocument([]byte(raw), doc.Path, overrides); err == nil {
		t.Fatal("accepted an undeclared location grant")
	}
}

func TestEmptyGlobalLocationListRoundTrip(t *testing.T) {
	doc, overrides := directoryDocument(t, fixtureDirectorySource, "")
	raw := append(doc.Raw, []byte("resourceLocations: []\n")...)
	loaded, err := config.ParseDocument(raw, doc.Path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.AllowedDirectories(loaded.Config.Plugins[0].Instances[0])) != 0 {
		t.Fatal("empty list inherited default directories")
	}
	data, err := yaml.Marshal(loaded.Config)
	if err != nil || !strings.Contains(string(data), "resourceLocations: []") {
		t.Fatalf("empty list lost on save: %v", err)
	}
}

func TestLocalMusicSelectsReadableLocalDirectories(t *testing.T) {
	doc, overrides := directoryDocument(t, "musicfs.plugin.source.localfiles", "")
	raw := strings.Replace(string(doc.Raw), "        config: {}", "        importDefaults: {importLyrics: false}\n        config: {musicRoots: [{id: albums, name: Albums, path: 'local://music/Albums'}]}", 1)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Albums"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, locations string
		allowed         bool
	}{
		{"omitted", "", false},
		{"empty", "resourceLocations: []\n", false},
		{"file location alone", fmt.Sprintf("resourceLocations: [{id: music, protocol: file, root: %q}]\n", filepath.ToSlash(dir)), false},
		{"local reader grant", "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.allowed {
				testkit.SetLocalMusicDirectories(t, doc.Config.DataRoot, map[string]string{"music": dir}, nil)
			}
			if err := os.WriteFile(doc.Path, []byte(raw+test.locations), 0600); err != nil {
				t.Fatal(err)
			}
			store, err := config.OpenStore(t.Context(), doc.Path, overrides, nil)
			if err != nil {
				t.Fatal(err)
			}
			current, err := config.InitializeLocalDirectories(t.Context(), store.Current(), func() []string {
				t.Fatal("Local Files attempted directory discovery")
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			i := current.Plugins[0].Instances[0]
			locations := config.AllowedDirectories(i)
			if i.Permissions != nil || i.PendingConfiguration == test.allowed {
				t.Fatalf("unexpected local source state: %+v", i)
			}
			if test.allowed {
				if len(locations) != 1 || locations[0] != "local://music" {
					t.Fatalf("unexpected locations: %+v", locations)
				}
				file, err := config.OpenDirectory(t.Context(), i, i.Config.MusicRoots[0].Path)
				if err != nil {
					t.Fatal(err)
				}
				file.Close()
				selected := config.ConfiguredDirectoryIDs(i)("local://music/albums")
				if (selected != nil) != (runtime.GOOS == "windows") {
					t.Fatalf("local path case did not match the platform: %v", selected)
				}
			} else if len(locations) != 0 {
				t.Fatalf("unconfigured locations granted access: %+v", locations)
			}
			for _, invalid := range []string{dir, "resource://music", "local://unknown", "resource://unknown"} {
				if _, err := config.BindDirectory(i, invalid); err == nil {
					t.Fatalf("granted an undeclared location: %q", invalid)
				}
			}
		})
	}
}

func TestLocalMusicSavedSelectionFollowsReaderRevocation(t *testing.T) {
	const pluginID = "musicfs.plugin.source.localfiles"
	doc, overrides := directoryDocument(t, pluginID, "        importDefaults: {importLyrics: false}\n")
	testkit.SetLocalMusicDirectories(t, doc.Config.DataRoot, map[string]string{"music": t.TempDir()}, nil)
	_, journal := prepare(t)
	store, err := config.OpenStore(t.Context(), doc.Path, overrides, journal)
	if err != nil {
		t.Fatal(err)
	}
	target := "local://music"
	roots := []config.RootSettings{{ID: "selected", Name: "Selected", Path: &target}}
	instance := doc.Config.Plugins[0].Instances[0]
	_, err = store.SetEnabled(t.Context(), config.Change{
		ExpectedRevision: store.Snapshot().Revision, IdempotencyKey: "save-root-selection",
		PluginID: pluginID, InstanceID: instance.InstanceID, Settings: &config.InstanceSettings{MusicRoots: &roots},
	})
	if err != nil {
		t.Fatal(err)
	}
	saved := store.Current().Plugins[0].Instances[0]
	if saved.PendingConfiguration || saved.Permissions != nil || len(saved.Config.MusicRoots) != 1 || saved.Config.MusicRoots[0].Path != target {
		t.Fatalf("selection was not saved against the reader grant: %+v", saved)
	}
	binding, err := config.BindDirectory(saved, target)
	if err != nil || binding.OpenLocal == nil {
		t.Fatalf("selection should have a reader-backed opener: %v", err)
	}
	testkit.SetLocalMusicDirectories(t, doc.Config.DataRoot, nil, nil)
	if handle, err := binding.OpenLocal(); err == nil {
		handle.Close()
		t.Fatal("saved opener retained access after the reader revoked its grant")
	}
	reopened, err := config.OpenStore(t.Context(), doc.Path, overrides, journal)
	if err != nil {
		t.Fatal(err)
	}
	revoked := reopened.Current().Plugins[0].Instances[0]
	if !revoked.PendingConfiguration || revoked.Permissions != nil || len(config.AllowedDirectories(revoked)) != 0 || len(revoked.Config.MusicRoots) != 1 || revoked.Config.MusicRoots[0].Path != target {
		t.Fatalf("saved selection inherited a revoked resource grant: %+v", revoked)
	}
	if _, err := config.BindDirectory(revoked, target); err == nil {
		t.Fatal("revoked selection remained accessible")
	}
}

func TestLocalAndRemoteMusicRootsWithSameID(t *testing.T) {
	const pluginID = "musicfs.plugin.source.localfiles"
	const remote = "resource://music"
	const local = "local://music"
	doc, _ := directoryDocument(t, pluginID, "        importDefaults: {importLyrics: false}\nresourceLocations: [{id: music, protocol: ftp, host: nas.test, root: /albums}]\n")
	dir := t.TempDir()
	testkit.SetLocalMusicDirectories(t, doc.Config.DataRoot, map[string]string{"music": dir}, nil)
	i := doc.Config.Plugins[0].Instances[0]
	roots := config.AllowedDirectories(i)
	if len(roots) != 2 || !slices.Contains(roots, local) || !slices.Contains(roots, remote) {
		t.Fatalf("reader and FTP roots with the same ID should both be selectable: %v", roots)
	}
	localBinding, err := config.BindDirectory(i, local)
	if err != nil || localBinding.Location.Protocol != "file" || localBinding.Location.Root != dir || localBinding.OpenLocal == nil {
		t.Fatalf("local selection did not bind to the file reader: %+v %v", localBinding, err)
	}
	checkRemote := func() {
		t.Helper()
		b, err := config.BindDirectory(i, remote)
		if err != nil || b.Location.Protocol != "ftp" || b.Location.Host != "nas.test" || b.OpenLocal != nil {
			t.Fatalf("reader settings changed the independent FTP selection: %+v %v", b, err)
		}
	}
	checkRemote()
	for uri, want := range map[string]string{local: dir, remote: ""} {
		if path, err := doc.Config.LocalResourcePath(pluginID, uri); err != nil || path != want {
			t.Fatalf("maintenance resolved %q to %q, expected %q: %v", uri, path, want, err)
		}
	}
	c := doc.Config
	c.Plugins[0].Instances[0].Config.MusicRoots = []config.MusicRoot{{ID: "ftp", Name: "Remote", Path: remote}}
	c.WriteBack.Roots = []config.WriteBackRoot{{InstanceID: i.InstanceID, RootID: "ftp", Fields: []string{"lyrics"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "writeBack") {
		t.Fatalf("remote selection with a matching local root ID must reject writeback: %v", err)
	}
	testkit.SetLocalMusicDirectories(t, doc.Config.DataRoot, nil, nil)
	if _, err := config.BindDirectory(i, local); err == nil {
		t.Fatal("revoked local selection resolved to an FTP location")
	}
	checkRemote()
}

func TestLocalMusicWritebackChecksCurrentWritableDirectory(t *testing.T) {
	const pluginID = "musicfs.plugin.source.localfiles"
	const target = "local://music/Albums"
	doc, _ := directoryDocument(t, pluginID, "        importDefaults: {importLyrics: false}\n")
	c := doc.Config
	i := &c.Plugins[0].Instances[0]
	dir := t.TempDir()
	albums := filepath.Join(dir, "Albums")
	if err := os.Mkdir(albums, 0700); err != nil {
		t.Fatal(err)
	}
	read := map[string]string{"music": dir}
	testkit.SetLocalMusicDirectories(t, c.DataRoot, read, nil)
	i.Config.MusicRoots = []config.MusicRoot{{ID: "selected", Name: "Albums", Path: target}}
	c.WriteBack.Enabled = true
	c.WriteBack.Roots = []config.WriteBackRoot{{InstanceID: i.InstanceID, RootID: "selected", Fields: []string{"lyrics"}}}
	if err := c.Validate(); err != nil {
		t.Fatalf("read-only music should preserve the deployment writeback settings: %v", err)
	}
	b, err := config.BindDirectory(*i, target)
	if err != nil || b.OpenWritable == nil {
		t.Fatalf("local selection requires a write authorization check: %v", err)
	}
	for _, tc := range []struct {
		name    string
		write   map[string]string
		allowed bool
	}{
		{"read only", nil, false},
		{"unrelated writable root", map[string]string{"output": t.TempDir()}, false},
		{"selected directory writable under a different ID", map[string]string{"output": albums}, true},
		{"write access revoked", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testkit.SetLocalMusicDirectories(t, c.DataRoot, read, tc.write)
			root, err := b.OpenWritable()
			if !tc.allowed {
				if err == nil {
					root.Close()
					t.Fatal("writeback opened a directory outside the current write grants")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err := root.WriteFile("track.cue", []byte("authorized"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(albums, "track.cue")); err != nil {
				t.Fatalf("write did not target the selected directory: %v", err)
			}
		})
	}
}

func TestNFSLocationIdentityDefaults(t *testing.T) {
	var locations config.ResourceLocations
	if err := yaml.Unmarshal([]byte("- {id: a, protocol: nfs, root: /music, host: nas}\n- {id: b, protocol: nfs, root: /music, host: nas, uid: 0, gid: 0}\n"), &locations); err != nil {
		t.Fatal(err)
	}
	if locations[0].UID != 65534 || locations[0].GID != 65534 || locations[1].UID != 0 || locations[1].GID != 0 {
		t.Fatal("unexpected NFS identity defaults")
	}
	data, err := yaml.Marshal(locations)
	if err != nil {
		t.Fatal(err)
	}
	var saved config.ResourceLocations
	if err = yaml.Unmarshal(data, &saved); err != nil || len(saved) != 2 || saved[1] != locations[1] {
		t.Fatalf("explicit NFS identity changed on save: %v", err)
	}
}
