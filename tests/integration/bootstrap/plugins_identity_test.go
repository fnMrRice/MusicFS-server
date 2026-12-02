package bootstrap_test

import (
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/src/app/bootstrap"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
)

func TestConfiguredLocalProviderHasPluginIdentityWithoutStartingWorker(t *testing.T) {
	for _, scenario := range []struct {
		name                      string
		plugin, instance, pending bool
	}{{"pending", true, true, true}, {"plugin-disabled", false, true, false}, {"instance-disabled", true, false, false}} {
		t.Run(scenario.name, func(t *testing.T) {
			cfg := serverConfig(t)
			id := instanceid.Canonical("renamed-local-instance")
			cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: scenario.plugin, Instances: []config.Instance{{InstanceID: id, Name: "Administrator alias", Enabled: scenario.instance, PendingConfiguration: scenario.pending}}}}
			for attempt := range 2 {
				base, stop := serve(t, cfg, bootstrap.ServeOptions{})
				var response struct{ Items []library.Provider }
				status := readJSON(t, base, "/api/v1/provider-instances", browserCookie(t, base, cfg.AccessToken), &response)
				stop()
				i := slices.IndexFunc(response.Items, func(p library.Provider) bool { return p.ID == id })
				if status != 200 || i < 0 || response.Items[i].Plugin == nil {
					t.Fatal("inactive local provider lost plugin declaration", attempt, status, response)
				}
				p := response.Items[i]
				if p.Plugin.ID != "musicfs.plugin.source.localfiles" || p.Plugin.Name != "Local Music" || p.Plugin.LocalizedNames["zh-Hans"] != "本地音乐" || p.Availability != "offline" || len(p.Capabilities) != 0 {
					t.Fatalf("invalid inactive provider: %+v", p)
				}
				if p.Name != "Administrator alias" {
					t.Fatal("plugin display name replaced configured alias")
				}
			}
		})
	}
}
