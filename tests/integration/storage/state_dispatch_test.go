package storage_test

import (
	"context"
	"encoding/json"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/declaration"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

func TestConfiguredDriverOwnsPluginState(t *testing.T) {
	ctx := context.Background()
	driver := sqlite.Driver()
	driver.Name = "registered-state-dispatch"
	driver.Identity = declaration.Native(driver.Name, "Test storage",
		declaration.Field("tenant", "text", "Tenant", "租户", "Database tenant.", "数据库租户。", ""))
	reads, opens := 0, 0
	verify := func(cfg plugindb.BackendConfig, plugin, instance string) {
		t.Helper()
		if cfg.Name != driver.Name || cfg.Options["tenant"] != "test" || !filepath.IsAbs(cfg.DataRoot) || plugin != "musicfs.plugin.source.localfiles" || instance != "b1548e96-3081-5c9c-8376-bf290e369d51" {
			t.Fatalf("state factory lost backend or instance scope: %+v, %s, %s", cfg, plugin, instance)
		}
	}
	driver.ReadPluginState = func(_ context.Context, cfg plugindb.BackendConfig, _ string, plugin, instance, key string) (pluginproto.StateValue, error) {
		verify(cfg, plugin, instance)
		reads++
		if key != "settings" {
			t.Fatalf("local source preloaded unexpected state key %q", key)
		}
		value := json.RawMessage(`"Registered state"`)
		return pluginproto.StateValue{Revision: 7, Value: value}, nil
	}
	driver.OpenPluginState = func(_ context.Context, cfg plugindb.BackendConfig, _ string, plugin, instance string) (plugindb.Backend, error) {
		verify(cfg, plugin, instance)
		opens++
		return &driverState{}, nil
	}
	if err := storage.Register(driver); err != nil {
		t.Fatal(err)
	}
	raw := `configVersion: 1
allowLoopbackHttp: true
allowedOrigins: ['http://127.0.0.1:8080']
storage: {backend: registered-state-dispatch}
plugins:
  - pluginId: musicfs.plugin.source.localfiles
    enabled: false
    instances:
      - instanceId: b1548e96-3081-5c9c-8376-bf290e369d51
        enabled: false
        name: From YAML
        config: {}
`
	root := t.TempDir()
	dir := filepath.Join(root, "data", "plugin-config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, driver.Identity.ID+".yaml"), []byte("configuration: {tenant: test}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "server.yaml")
	doc, err := config.ParseDocument(testkit.DeploymentFixture(t, []byte(raw), path), path, map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 0 || opens != 0 || doc.Config.Plugins[0].Instances[0].Name != "From YAML" {
		t.Fatal("instance settings were not read independently from YAML", reads, opens)
	}
	if _, err := os.Stat(config.PluginDatabasePath(doc.Config)); !os.IsNotExist(err) {
		t.Fatal("preload unexpectedly created a SQLite file", err)
	}
	value, err := plugindb.ReadBackend(ctx, config.PluginDatabaseBackend(doc.Config), config.PluginDatabasePath(doc.Config), "musicfs.plugin.source.localfiles", "b1548e96-3081-5c9c-8376-bf290e369d51", "settings")
	if err != nil || reads != 1 || value.Revision != 7 {
		t.Fatal("state read bypassed the configured driver", value, err)
	}
	backend, err := plugindb.OpenBackend(ctx, config.PluginDatabaseBackend(doc.Config), config.PluginDatabasePath(doc.Config), "musicfs.plugin.source.localfiles", "b1548e96-3081-5c9c-8376-bf290e369d51")
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	result, err := backend.CompareAndSet(ctx, pluginproto.StateRequest{Key: "settings", Value: json.RawMessage(`"changed"`)})
	if err != nil || result.Revision != 18 || opens != 1 {
		t.Fatal("state writes bypassed the registered driver", result, err)
	}
}
