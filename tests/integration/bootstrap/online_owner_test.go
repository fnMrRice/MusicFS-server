package bootstrap_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/app/bootstrap"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
)

func TestTokenSeesAllConfiguredOnlineInstancesAfterRestart(t *testing.T) {
	const firstID = "3bdd4699-d687-43f4-a96f-1ff50d5b2cce"
	const secondID = "ef74c8ed-9cce-491d-9075-9a80e180884d"
	cfg := serverConfig(t)
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.netease", Instances: []config.Instance{{InstanceID: firstID}, {InstanceID: secondID}}}}
	for range 2 {
		base, stop := serve(t, cfg, bootstrap.ServeOptions{})
		var list struct{ Items []onlinehost.Instance }
		if status := readJSON(t, base, "/api/v1/online-instances", browserCookie(t, base, cfg.AccessToken), &list); status != 200 {
			t.Fatalf("online instance list failed: %d", status)
		}
		if len(list.Items) != 2 || list.Items[0].InstanceID != firstID || list.Items[1].InstanceID != secondID {
			t.Fatalf("invalid library instance list: %+v", list.Items)
		}
		stop()
	}
}
