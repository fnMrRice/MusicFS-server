package plugincontrol_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	postgres "github.com/fnMrRice/MusicFS-server/plugins/database/postgres/options"
	sqlite "github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

type infrastructureRepository struct {
	plugincontrol.Repository
	available bool
}

func (*infrastructureRepository) RecoverPluginOperations(context.Context) error { return nil }
func (r *infrastructureRepository) Available() bool                             { return r.available }

func managedItem(t *testing.T, manager *plugincontrol.Manager, id string) plugincontrol.Plugin {
	t.Helper()
	for _, item := range manager.Snapshot().Items {
		if item.PluginID == id {
			return item
		}
	}
	t.Fatal("missing managed plugin", id)
	return plugincontrol.Plugin{}
}

func TestDatabasePluginsAlwaysEnabledAndConfigurationRemainsReadOnly(t *testing.T) {
	declarations := []plugincontrol.StorageDeclaration{
		{Backend: "sqlite", Version: bundledplugin.SQLiteVersion, Identity: sqlite.Identity()},
		{Backend: "postgres", Version: bundledplugin.PostgresVersion, Identity: postgres.Identity()},
	}
	for _, selected := range []string{"sqlite", "postgres"} {
		t.Run(selected, func(t *testing.T) {
			repo := &infrastructureRepository{available: true}
			cfg := config.Config{Storage: config.StorageConfig{Backend: selected, Options: map[string]string{"token": "private-db-token"}}}
			manager, err := plugincontrol.New(t.Context(), cfg, nil, repo, declarations...)
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()
			for _, declaration := range declarations {
				item := managedItem(t, manager, declaration.Identity.ID)
				if !item.Required || item.StateMutable || !item.ConfiguredEnabled || !item.SettingsAvailable || len(item.Instances) != 0 {
					t.Fatal("database plugin must remain enabled and have settings", item)
				}
				if item.Plugin.Validate(item.PluginID) != nil || item.Version != declaration.Version || len(item.Plugin.Configuration) == 0 || len(item.Plugin.Preference) != 0 {
					t.Fatal("missing database plugin metadata or read-only settings", item.Plugin)
				}
				wantState := "idle"
				if declaration.Backend == selected {
					wantState = "ready"
				}
				if item.Storage == nil || item.Storage.Backend != declaration.Backend || item.Storage.Mode != "builtin" || item.Storage.Selected != (declaration.Backend == selected) || item.Storage.RuntimeState != wantState {
					t.Fatal("incorrect database plugin selection or health", item.Storage)
				}
				for _, instanceID := range []string{"", "unknown-instance"} {
					if _, err := manager.Change(t.Context(), "admin", config.Change{PluginID: item.PluginID, InstanceID: instanceID, Enabled: false}); err == nil || !strings.Contains(err.Error(), "startup configuration") {
						t.Fatal("database state change was not rejected", err)
					}
				}
			}
			repo.available = false
			for _, d := range declarations {
				want := "idle"
				if d.Backend == selected {
					want = "unavailable"
				}
				if got := managedItem(t, manager, d.Identity.ID).Storage.RuntimeState; got != want {
					t.Fatalf("%s health = %s, want %s", d.Backend, got, want)
				}
			}
			raw, err := json.Marshal(manager.Snapshot())
			if err != nil || strings.Contains(string(raw), "private-db-token") {
				t.Fatal("database inventory exposed deployment credentials", err)
			}
		})
	}
}
