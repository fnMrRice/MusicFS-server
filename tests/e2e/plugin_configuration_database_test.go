package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestResourceLocationDirectoryWorkflow(t *testing.T) {
	databaseConfiguredLocalDirectory(t, "sqlite", map[string]string{"path": "library/catalog.db", "statePath": "private/provider.db"})
}

func TestPostgresConfiguredLocalDirectoryWorkflow(t *testing.T) {
	databaseConfiguredLocalDirectory(t, "postgres", testkit.PostgresOptions(t))
}

func databaseConfiguredLocalDirectory(t *testing.T, backend string, options map[string]string) {
	t.Helper()
	music := t.TempDir()
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "first.wav"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	cfg.Storage.Backend = backend
	testkit.WriteDatabasePluginConfig(t, cfg.DataRoot, backend, options)
	if backend == "sqlite" {
		watchIdlePostgres(t, cfg.DataRoot)
	}
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{InstanceID: "b1548e96-3081-5c9c-8376-bf290e369d51", Enabled: true}}}}
	cfg.ResourceLocations = config.ResourceLocations{{ID: "music", Protocol: "file", Root: music}}
	const selected = "resource://music"
	disableLocalLyricsImport(&cfg)
	path := writeYAMLConfiguration(t, cfg)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stop := startAudioYAMLServer(t, path, cfg, base)
	defer func() { stop() }()
	c := login(t, base, cfg.AccessToken)
	status, raw, _ := c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
	if status != 200 || !bytes.Contains(raw, []byte("pending_configuration")) {
		t.Fatalf("empty provider was not pending: %d %s", status, raw)
	}
	var catalog plugincontrol.Snapshot
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	assertStorageCannotBeDisabled(t, c, catalog, backend)
	assertDatabaseConfig(t, c, catalog, backend, options)
	declared := map[string]string{}
	for _, p := range catalog.Items {
		if p.Plugin == nil || len(p.Plugin.Features) != 1 || p.Plugin.Features[0] != resource.Feature || p.Builtin == nil {
			continue
		}
		declared[p.Plugin.Name] = strings.Join(p.Builtin.Capabilities, ",")
		if p.Plugin.Name == "本地文件读取" {
			if !p.Builtin.Configured || strings.Join(p.Builtin.LocationIDs, ",") != "music" {
				t.Fatalf("file reader does not advertise the music location: %+v", p.Builtin)
			}
		} else if p.Builtin.Configured || len(p.Builtin.LocationIDs) != 0 {
			t.Fatalf("reader %s unexpectedly advertises a location: %+v", p.Plugin.Name, p.Builtin)
		}
	}
	if declared["本地文件读取"] != "file" || declared["NAS文件读取"] != "smb,nfs" ||
		declared["FTP文件读取"] != "ftp" || declared["WebDAV文件读取"] != "webdav" || declared["HTTP文件读取"] != "http,https" {
		t.Fatalf("wrong resource plugins: %v", declared)
	}
	status, raw, _ = c.request(t, "GET", "/api/v1/admin/plugin-instances/b1548e96-3081-5c9c-8376-bf290e369d51/directories", nil, "")
	if status != 200 || !bytes.Contains(raw, []byte(selected)) {
		t.Fatalf("missing authorized location: %d %s", status, raw)
	}
	op := libraryManagementChange(t, c, "/api/v1/admin/plugin-instances/b1548e96-3081-5c9c-8376-bf290e369d51/configuration", map[string]any{"musicRoots": []config.MusicRoot{{ID: "music", Name: "Music", Path: selected}}})
	waitLibraryOperation(t, c, op.ID)
	tracks := scanProvider(t, c, "b1548e96-3081-5c9c-8376-bf290e369d51", "database-initial-scan")
	if len(tracks) != 1 {
		t.Fatal("API-selected root was not scanned")
	}
	first := tracks["first.wav"].ID
	saved, _ := os.ReadFile(path)
	if !bytes.Equal(original, saved) {
		t.Fatal("API changed deployment configuration")
	}
	stop()
	stop = startAudioYAMLServer(t, path, cfg, base)
	c = login(t, base, cfg.AccessToken)
	tracks = scanProvider(t, c, "b1548e96-3081-5c9c-8376-bf290e369d51", "database-restored-scan")
	if len(tracks) != 1 || tracks["first.wav"].ID != first {
		t.Fatal("restart lost database root or track identity")
	}
	for _, path := range []string{"musicfs.sqlite", "providers/plugin-config.sqlite"} {
		if _, err := os.Stat(filepath.Join(cfg.DataRoot, path)); !os.IsNotExist(err) {
			t.Fatalf("unexpected default SQLite file %s: %v", path, err)
		}
	}
	if backend == "sqlite" {
		for _, path := range options {
			assertSQLiteFile(t, filepath.Join(cfg.DataRoot, path))
		}
	} else {
		assertPostgresConnections(t, options, true)
		stop()
		cfg.Storage.Backend = "sqlite"
		stop = startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
		c = login(t, base, cfg.AccessToken)
		_, raw, _ := c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
		if err := json.Unmarshal(raw, &catalog); err != nil {
			t.Fatal(err)
		}
		assertStorageCannotBeDisabled(t, c, catalog, "sqlite")
		assertPostgresConnections(t, options, false)
		assertSQLiteFile(t, filepath.Join(cfg.DataRoot, "musicfs.sqlite"))
	}
}
