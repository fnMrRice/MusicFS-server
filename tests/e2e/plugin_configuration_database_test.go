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

func TestDatabaseConfiguredLocalDirectoryWorkflow(t *testing.T) {
	databaseConfiguredLocalDirectory(t, config.StorageConfig{}, false)
}

func TestResourceLocationDirectoryWorkflow(t *testing.T) {
	databaseConfiguredLocalDirectory(t, config.StorageConfig{}, true)
}

func TestPostgresConfiguredLocalDirectoryWorkflow(t *testing.T) {
	databaseConfiguredLocalDirectory(t, config.StorageConfig{Backend: "postgres", Options: testkit.PostgresOptions(t)}, false)
}

func databaseConfiguredLocalDirectory(t *testing.T, storage config.StorageConfig, useLocation bool) {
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
	cfg.Storage = storage
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Executable: build(t, "musicfs-plugin-local"), Enabled: true, Instances: []config.Instance{{InstanceID: "b1548e96-3081-5c9c-8376-bf290e369d51", Enabled: true, Permissions: &config.Permissions{ReadDirectories: []string{music}}}}}}
	selected := music
	if useLocation {
		cfg.ResourceLocations = config.ResourceLocations{{ID: "music", Protocol: "file", Root: music}}
		cfg.Plugins[0].Instances[0].Permissions = nil
		selected = "resource://music"
	}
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
	if storage.Backend == "postgres" && !bytes.Contains(raw, []byte("musicfs.plugin.storage.postgres")) {
		t.Fatal("server did not report the configured PostgreSQL backend")
	}
	if useLocation {
		var catalog plugincontrol.Snapshot
		if err := json.Unmarshal(raw, &catalog); err != nil {
			t.Fatal(err)
		}
		declared := map[string]string{}
		for _, p := range catalog.Items {
			if p.Plugin != nil && len(p.Plugin.Features) == 1 && p.Plugin.Features[0] == resource.Feature && p.Builtin != nil {
				declared[p.Plugin.Name] = strings.Join(p.Builtin.Capabilities, ",")
				if p.Builtin.Configured != (p.Plugin.Name == "本地文件读取") {
					t.Fatalf("unexpected configuration status for %s: %v", p.Plugin.Name, p.Builtin.Configured)
				}
			}
		}
		if declared["本地文件读取"] != "file" || declared["NAS文件读取"] != "smb,nfs" ||
			declared["FTP文件读取"] != "ftp" || declared["WebDAV文件读取"] != "webdav" || declared["HTTP文件读取"] != "http,https" {
			t.Fatalf("wrong resource plugins: %v", declared)
		}
		status, raw, _ := c.request(t, "GET", "/api/v1/admin/plugin-instances/b1548e96-3081-5c9c-8376-bf290e369d51/directories", nil, "")
		if status != 200 || !bytes.Contains(raw, []byte(selected)) {
			t.Fatalf("missing authorized location: %d %s", status, raw)
		}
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
	if storage.Backend == "postgres" {
		for _, path := range []string{"musicfs.sqlite", "providers/plugin-config.sqlite"} {
			if _, err := os.Stat(filepath.Join(cfg.DataRoot, path)); !os.IsNotExist(err) {
				t.Fatalf("unexpected local SQLite file %s: %v", path, err)
			}
		}
	}
}
