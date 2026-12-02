package config_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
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

func TestLocalMusicSelectsOnlyResourceLocations(t *testing.T) {
	doc, overrides := directoryDocument(t, "musicfs.plugin.source.localfiles", "")
	raw := strings.Replace(string(doc.Raw), "        config: {}", "        importDefaults: {importLyrics: false}\n        config: {musicRoots: [{id: albums, name: Albums, path: 'resource://music/Albums'}]}", 1)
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
		{"configured", fmt.Sprintf("resourceLocations: [{id: music, protocol: file, root: %q}]\n", filepath.ToSlash(dir)), true},
	} {
		t.Run(test.name, func(t *testing.T) {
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
				if len(locations) != 1 || locations[0] != "resource://music" {
					t.Fatalf("unexpected locations: %+v", locations)
				}
				file, err := config.OpenDirectory(t.Context(), i, i.Config.MusicRoots[0].Path)
				if err != nil {
					t.Fatal(err)
				}
				file.Close()
				selected := config.ConfiguredDirectoryIDs(i)("resource://music/albums")
				if (selected != nil) != (runtime.GOOS == "windows") {
					t.Fatalf("local path case did not match the platform: %v", selected)
				}
			} else if len(locations) != 0 {
				t.Fatalf("unconfigured locations granted access: %+v", locations)
			}
			for _, invalid := range []string{dir, "resource://unknown"} {
				if _, err := config.BindDirectory(i, invalid); err == nil {
					t.Fatalf("granted an undeclared location: %q", invalid)
				}
			}
		})
	}
}

func TestLocalMusicSavedSelectionFollowsLocationRevocation(t *testing.T) {
	const pluginID = "musicfs.plugin.source.localfiles"
	location := fmt.Sprintf("resourceLocations: [{id: music, protocol: file, root: %q}]\n", filepath.ToSlash(t.TempDir()))
	doc, overrides := directoryDocument(t, pluginID, "        importDefaults: {importLyrics: false}\n"+location)
	_, journal := prepare(t)
	store, err := config.OpenStore(t.Context(), doc.Path, overrides, journal)
	if err != nil {
		t.Fatal(err)
	}
	target := "resource://music"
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
		t.Fatalf("selection was not saved against resource locations: %+v", saved)
	}
	if err := os.WriteFile(doc.Path, []byte(strings.Replace(string(doc.Raw), location, "resourceLocations: []\n", 1)), 0600); err != nil {
		t.Fatal(err)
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
