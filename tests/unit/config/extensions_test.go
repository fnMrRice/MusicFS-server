package config_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"go.yaml.in/yaml/v3"
)

func TestExtensionConfigurationAndEditorSchema(t *testing.T) {
	digest := strings.Repeat("a", 64)
	external := "plugins: []\nstorage: {backend: plugin, executable: './storage-worker', sha256: '" + digest + "'}\n"
	for name, tc := range map[string]struct {
		raw string
		ok  bool
	}{
		"default sqlite":         {minimalYAML + "storage: {backend: sqlite}\n", true},
		"cannot disable storage": {minimalYAML + "storage: {backend: sqlite, enabled: false}\n", false},
		"external storage":       {minimalYAML + external, false},
		"missing hash":           {minimalYAML + "storage: {backend: plugin, executable: worker}\n", false},
		"driver executable":      {minimalYAML + "storage: {backend: sqlite, executable: worker}\n", false},
		"unknown field":          {minimalYAML + "storage: {backend: sqlite, password: secret}\n", false},
		"inline plugin options":  {minimalYAML + "storage: {backend: sqlite, options: {}}\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := parse(t, tc.raw)
			if (err == nil) != tc.ok {
				t.Fatalf("loader validity differs: %v", err)
			}
			var v any
			if err := yaml.Unmarshal([]byte(tc.raw), &v); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			err = fixtureSchemas(t).Validate(testkit.DecodeJSON(t, raw))
			// 静态 Schema 接受注册形状；是否存在对应工厂由加载器校验。
			if (err == nil) != (tc.ok) {
				t.Fatalf("schema validity differs: %v", err)
			}
			if tc.ok && strings.Contains(tc.raw, "backend: plugin") && !filepath.IsAbs(doc.Config.Storage.Executable) {
				t.Fatal("storage executable was not resolved against configuration directory")
			}
		})
	}
}

func TestStorageSnapshotRedactionAndCopyIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.yaml")
	raw := minimalYAML + "plugins: []\nstorage: {backend: sqlite}\n"
	writeDatabaseYAML(t, filepath.Dir(path), "sqlite", "  path: PRIVATE-library.sqlite\n")
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(raw), path), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := config.OpenStore(context.Background(), path, map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current := store.Current()
	current.Storage.Options["path"] = "changed"
	if store.Current().Storage.Options["path"] != filepath.Join(current.DataRoot, "PRIVATE-library.sqlite") {
		t.Fatal("storage configuration shares mutable data")
	}
	snapshot := store.Snapshot()
	if len(snapshot.Config.Storage.Options) != 0 || len(snapshot.Config.Storage.Args) != 0 || snapshot.Config.Storage.Executable != "" {
		t.Fatal("storage settings exposed in snapshot")
	}
	body, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(body), "PRIVATE-") {
		t.Fatal("private storage configuration exposed in JSON")
	}
}

func TestStartupSettingsPreserveExplicitEmptyCollections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.yaml")
	digest := strings.Repeat("a", 64)
	raw := minimalYAML + "plugins: []\nstorage: {backend: sqlite}\n" +
		"audioDSP: {chain: [], plugins: [{name: example, executable: './dsp', sha256: '" + digest + "', args: []}]}\n"
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(raw), path), 0600); err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}
	doc, err := config.ReadDocument(path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	store, err := config.OpenStoreForStartup(context.Background(), path, overrides, nil, doc.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !config.SameStartupSettings(doc.Config, store.Current()) {
		t.Fatal("cloning empty deployment arguments requires an unnecessary restart")
	}
}

func TestDeploymentChangesRequireRestartBeforeDatabaseReads(t *testing.T) {
	for name, change := range map[string]string{
		"storage": "",
		"roots":   "dataRoot: './new-data'\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "server.yaml")
			original := minimalYAML + pluginYAML
			if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(original), path), 0600); err != nil {
				t.Fatal(err)
			}
			overrides := map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}
			store, err := config.OpenStore(context.Background(), path, overrides, nil)
			if err != nil {
				t.Fatal(err)
			}
			before := store.Current()
			if name == "storage" {
				writeDatabaseYAML(t, filepath.Dir(path), "sqlite", "  statePath: changed.sqlite\n")
				if snapshot := store.Snapshot(); !snapshot.DiskChanged || !snapshot.RestartRequired {
					t.Fatal("database plugin configuration changes must require restart")
				}
			} else if err = os.WriteFile(path, testkit.DeploymentFixture(t, []byte(original+change), path), 0600); err != nil {
				t.Fatal(err)
			}
			if err = store.Reload(context.Background()); err == nil || !strings.Contains(err.Error(), "restart") {
				t.Fatalf("deployment change was not rejected before reading state: %v", err)
			}
			if !config.SameStartupSettings(before, store.Current()) {
				t.Fatal("failed reload changed runtime deployment")
			}
			if _, err = config.OpenStoreForStartup(context.Background(), path, overrides, nil, before); err == nil {
				t.Fatal("startup drift accepted")
			}
		})
	}
}

func TestPrivateStatePathIsCheckedBeforePluginPreload(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "server.yaml")
	raw := minimalYAML + `plugins:
  - pluginId: musicfs.plugin.content.cd_album
    enabled: false
    instances:
      - instanceId: local
        enabled: false
        config: {}
`
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(raw), path), 0600); err != nil {
		t.Fatal(err)
	}
	writeDatabaseYAML(t, root, "sqlite", "  statePath: ../server.yaml\n")
	_, err := config.ReadDocument(path, map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"})
	if err == nil || !strings.Contains(err.Error(), "overlap server configuration") {
		t.Fatalf("expected database path validation before the source configuration is preloaded: %v", err)
	}
}
