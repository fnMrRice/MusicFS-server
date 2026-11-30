package plugincontrol_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

type infrastructureRepository struct {
	plugincontrol.Repository
	version   string
	available bool
}

func (*infrastructureRepository) RecoverPluginOperations(context.Context) error { return nil }
func (r *infrastructureRepository) PluginVersion() string                       { return r.version }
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

func TestInfrastructureIsListedWithoutOptionalInstances(t *testing.T) {
	manager, err := plugincontrol.New(t.Context(), config.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	storage := managedItem(t, manager, "musicfs.plugin.storage.sqlite")
	if !storage.Required || storage.StateMutable || !storage.ConfiguredEnabled || storage.Version != bundledplugin.SQLiteVersion || storage.Storage.RuntimeState != "unknown" || storage.Storage.Mode != "builtin" || len(storage.Instances) != 0 {
		t.Fatalf("invalid required storage declaration: %+v", storage)
	}
	for _, item := range []plugincontrol.Plugin{storage} {
		if item.Plugin.Validate(item.PluginID) != nil {
			t.Fatal("invalid infrastructure identity", item.Plugin)
		}
		for _, enabled := range []bool{false, true} {
			if _, err := manager.Change(t.Context(), "admin", config.Change{PluginID: item.PluginID, Enabled: enabled}); err == nil || !strings.Contains(err.Error(), "startup configuration") {
				t.Fatal("infrastructure state change was not rejected", err)
			}
		}
	}
}

func TestExternalStorageUsesVerifiedVersionAndMemoryAvailability(t *testing.T) {
	repo := &infrastructureRepository{version: "3.2.1-rc.1", available: true}
	cfg := config.Config{Storage: config.StorageConfig{Backend: "plugin", Executable: "private-db-path", SHA256: "private-db-sha", Args: []string{"private-db-argument"}, Options: map[string]string{"token": "private-db-token"}}}
	manager, err := plugincontrol.New(t.Context(), cfg, nil, repo, "9.9.9-adapter")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	item := managedItem(t, manager, "musicfs.plugin.storage.plugin")
	if item.Plugin.Name != "External Database" || item.Version != repo.version || !item.Required || item.StateMutable || item.Storage.RuntimeState != "ready" || item.Storage.Mode != "process" {
		t.Fatal("external database metadata guessed its identity or release", item)
	}
	repo.available = false
	if managedItem(t, manager, item.PluginID).Storage.RuntimeState != "unavailable" {
		t.Fatal("storage health did not reflect host-local availability")
	}
	raw, err := json.Marshal(manager.Snapshot())
	if err != nil || strings.Contains(string(raw), "private-db-") {
		t.Fatal("storage projection exposed deployment authority", string(raw), err)
	}
	repo.version = ""
	if unexpected, err := plugincontrol.New(t.Context(), cfg, nil, repo, "9.9.9-adapter"); err == nil {
		unexpected.Close()
		t.Fatal("transport adapter version was used as an external backend release")
	}
}
