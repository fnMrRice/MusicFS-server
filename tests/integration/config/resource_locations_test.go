package config_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"go.yaml.in/yaml/v3"
)

func TestResourceLocationGrants(t *testing.T) {
	doc, overrides := defaultDirectoriesDocument(t, "")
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
	doc, overrides := defaultDirectoriesDocument(t, "")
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
