package plugincontrol_test

import (
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestInfrastructureHTTPInventoryAndStateProtection(t *testing.T) {
	h := setup(t)
	server, cookie := managementHTTP(t, h.manager)
	w := managementRequest(server, cookie, "GET", "/admin/plugins", "", "", "")
	requireHTTP(t, w, 200, "")
	testkit.ValidateHTTP(t, "PluginManagementSnapshot", w.Body.Bytes())
	revision := w.Header().Get("ETag")
	var snapshot plugincontrol.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, item := range snapshot.Items {
		if item.Storage == nil && item.Builtin == nil {
			if !item.StateMutable {
				t.Fatal("ordinary plugin lost state control", item.Plugin.ID)
			}
			continue
		}
		seen[item.Plugin.ID] = true
		if item.StateMutable != config.ResourcePlugin(item.Plugin.ID) || len(item.Instances) != 0 {
			t.Fatal("infrastructure exposed optional instance control", item)
		}
		if item.Storage != nil {
			selected := item.Storage.Backend == "sqlite"
			if !item.Required || !item.ConfiguredEnabled || item.Storage.Selected != selected || selected && item.Storage.RuntimeState != "ready" || !selected && item.Storage.RuntimeState != "idle" {
				t.Fatal("database was not marked enabled with correct selection and health", item)
			}
		}
		if item.StateMutable {
			continue
		}
		for _, body := range []string{`{"enabled":false}`, `{"enabled":false,"mode":"force"}`, `{"enabled":true}`} {
			result := managementRequest(server, cookie, "PUT", "/admin/plugins/"+item.Plugin.ID+"/state", body, revision, "protected-"+item.Plugin.ID)
			requireHTTP(t, result, 415, "UNSUPPORTED")
		}
		result := managementRequest(server, cookie, "GET", "/admin/plugins/"+item.Plugin.ID+"/instances", "", "", "")
		requireHTTP(t, result, 200, "")
		testkit.ValidateHTTP(t, "ManagedPluginInstances", result.Body.Bytes())
	}
	if !seen["musicfs.plugin.storage.sqlite"] || !seen["musicfs.plugin.storage.postgres"] {
		t.Fatal("missing infrastructure inventory", seen)
	}
	for _, id := range []string{"musicfs.plugin.analysis.chromaprint", "musicfs.plugin.tags.flac", "musicfs.plugin.matching.standard", "musicfs.plugin.transform.thumbnail"} {
		if !seen[id] {
			t.Fatal("missing builtin algorithm inventory", id)
		}
	}
	if h.manager.Snapshot().Revision != snapshot.Revision || h.manager.Snapshot().RestartRequired {
		t.Fatal("rejected infrastructure changes modified persisted state")
	}
}
