package config_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"go.yaml.in/yaml/v3"
)

func TestConfiguredDatabaseFilesStayOutsideSharedDirectories(t *testing.T) {
	doc, err := parse(t, minimalYAML+"plugins: []\n")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	private := filepath.Join(root, "private")
	library := filepath.Join(root, "music")
	for _, tc := range []struct {
		name    string
		backend string
		options map[string]string
	}{
		{"library", "sqlite", map[string]string{"path": filepath.Join(private, "library.db")}},
		{"plugin state", "sqlite", map[string]string{"statePath": filepath.Join(private, "state.db")}},
		{"database credentials", "postgres", map[string]string{"host": "localhost", "database": "musicfs", "user": "musicfs", "passwordFile": filepath.Join(private, "password")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := doc.Config
			c.Storage.Backend, c.Storage.Options = tc.backend, tc.options
			if err := c.ValidateDownloadDirectory(private); err == nil {
				t.Fatal("database directory accepted as download directory")
			}
			if err := c.ValidateDownloadDirectory(library); err != nil {
				t.Fatal(err)
			}
			c.WebRoot = private
			if err := c.Validate(); err == nil {
				t.Fatal("database directory accepted as web root")
			}
			c.WebRoot = ""
			c.ResourceLocations = config.ResourceLocations{{ID: "published", Protocol: "file", Root: private}}
			if err := c.Validate(); err == nil {
				t.Fatal("database directory accepted as shared local resource")
			}
			c.ResourceLocations[0].Root = library
			if err := c.Validate(); err != nil {
				t.Fatalf("disjoint sibling directory rejected: %v", err)
			}
		})
	}
}

func TestSwitchingDatabaseKeepsIdleDatabaseDirectoriesPrivate(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	sqlDir := filepath.Join(root, "old-sqlite")
	credentials := filepath.Join(root, "postgres-credentials")
	public := filepath.Join(root, "music")
	for _, dir := range []string{sqlDir, credentials, public} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	testkit.WriteDatabasePluginConfig(t, data, "sqlite", map[string]string{"path": filepath.Join(sqlDir, "catalog.db")})
	testkit.WriteDatabasePluginConfig(t, data, "postgres", map[string]string{"host": "localhost", "database": "library", "user": "library", "passwordFile": filepath.Join(credentials, "password")})
	files := config.NewPluginOptionFiles(config.Config{DataRoot: data})
	if err := files.Register((local.Plugin{}).Identity()); err != nil {
		t.Fatal(err)
	}
	roots := []pluginproto.DirectoryRoot{{ID: "library", Path: public}, {ID: "sql", Path: sqlDir}, {ID: "credentials", Path: credentials}}
	doc, err := yaml.Marshal(map[string]any{"preference": map[string][]pluginproto.DirectoryRoot{"readRoots": roots, "writeRoots": roots}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "plugin-config", local.PluginID+".yaml"), doc, 0600); err != nil {
		t.Fatal(err)
	}
	text := minimalYAML + "plugins: []\ndataRoot: " + strconv.Quote(data) + "\n"
	loaded, err := config.ParseDocument([]byte(text), filepath.Join(root, "deploy", "server.yaml"), map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ selected, idle, dir string }{{"sqlite", "credentials", credentials}, {"postgres", "sql", sqlDir}} {
		t.Run(tc.selected, func(t *testing.T) {
			c := loaded.Config
			c.Storage = config.StorageConfig{Backend: tc.selected}
			if err := c.ResolveDatabaseOptions(); err != nil {
				t.Fatal(err)
			}
			c.PluginOptions = files
			ids := []string{"library", tc.idle}
			fs := c.Files("musicfs.plugin.source.localfiles", config.Instance{FileAccess: config.FileAccess{ReadRoots: ids, WriteRoots: ids}})
			for _, write := range []bool{false, true} {
				if _, err := fs.Resolve(t.Context(), tc.idle, write); pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
					t.Fatalf("local file access accepted idle database directory, write=%v: %v", write, err)
				}
				if _, err := fs.Resolve(t.Context(), "library", write); err != nil {
					t.Fatalf("legitimate file scope rejected, write=%v: %v", write, err)
				}
			}
			c.ResourceLocations = config.ResourceLocations{{ID: "published", Protocol: "file", Root: tc.dir}}
			if err := c.Validate(); err == nil {
				t.Fatal("idle database directory accepted as shared local resource")
			}
		})
	}
}
