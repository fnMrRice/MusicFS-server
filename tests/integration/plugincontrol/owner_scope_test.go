package plugincontrol_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/plugindisplay"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPluginManagementListsEveryLibraryInstance(t *testing.T) {
	const pluginID = "musicfs.plugin.source.netease"
	ids := []string{"3bdd4699-d687-43f4-a96f-1ff50d5b2cce", "ef74c8ed-9cce-491d-9075-9a80e180884d", "720f3da0-a1ec-465f-b3f4-d2193c5adfb3"}
	manager, err := plugincontrol.New(context.Background(), config.Config{Plugins: []config.Plugin{
		{PluginID: pluginID, Instances: []config.Instance{{InstanceID: ids[0]}, {InstanceID: ids[1]}, {InstanceID: ids[2]}}},
		{PluginID: "musicfs.plugin.decoder.ncm", Instances: []config.Instance{{InstanceID: ncmInstanceID}}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	for index, id := range ids {
		name := []string{"First account", "Second account", "Third account"}[index]
		if err := manager.Register(id, plugincontrol.Hooks{AccountName: func(context.Context, string) string { return name },
			DisplayCount: func() *plugindisplay.Count {
				return &plugindisplay.Count{Value: int64(index + 1), Unit: "tracks", LocalizedUnits: map[string]string{"zh": "首"}}
			},
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	server, cookie := managementHTTP(t, manager)
	w := managementRequest(server, cookie, "GET", "/admin/plugins", "", "", "")
	requireHTTP(t, w, 200, "")
	testkit.ValidateHTTP(t, "PluginManagementSnapshot", w.Body.Bytes())
	var snapshot plugincontrol.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Items) < 2 || len(snapshot.Items[0].Instances) != len(ids) || len(snapshot.Items[1].Instances) != 1 {
		t.Fatal("missing configured instances", snapshot)
	}
	count := snapshot.Items[0].DisplayCount
	if count == nil || count.Value != 6 || count.Unit != "tracks" || count.LocalizedUnits["zh"] != "首" || snapshot.Items[1].DisplayCount != nil {
		t.Fatal("invalid library-wide plugin counts", snapshot)
	}
	for index, item := range snapshot.Items[0].Instances {
		if item.InstanceID != ids[index] || item.AccountName == "" {
			t.Fatal("missing platform instance or account", item)
		}
	}
	w = managementRequest(server, cookie, "GET", "/admin/plugins/"+pluginID+"/instances", "", "", "")
	requireHTTP(t, w, 200, "")
	testkit.ValidateHTTP(t, "ManagedPluginInstances", w.Body.Bytes())
	var instances struct{ Items []plugincontrol.Instance }
	if json.Unmarshal(w.Body.Bytes(), &instances) != nil || len(instances.Items) != len(ids) {
		t.Fatal("plugin instance list is incomplete", w.Body.String())
	}
	requireHTTP(t, managementRequest(server, nil, "GET", "/admin/plugins", "", "", ""), 401, "AUTH_REQUIRED")
}
