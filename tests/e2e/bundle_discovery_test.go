package e2e_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/scraper/online"
	"github.com/fnMrRice/MusicFS-server/src/plugins/builtinplugins"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestBundledPluginsAutostartPendingAndPersistedDisable(t *testing.T) {
	cfg, base := yamlServiceConfig(t)
	cfg.PluginBundle = build(t, "musicfs-plugins")
	path := writeYAMLConfiguration(t, cfg)
	stop := startAudioYAMLServer(t, path, cfg, base)
	c := login(t, base, cfg.AccessToken)
	expectedItems := 13 + len(online.Catalog(http.DefaultClient, online.Credentials{})) + len(builtinplugins.ContentTypes())
	check := func(ncmState string, restartRequired bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; {
			code, raw, _ := c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
			var snapshot plugincontrol.Snapshot
			if code != 200 || json.Unmarshal(raw, &snapshot) != nil {
				t.Fatalf("plugins: %d %s", code, raw)
			}
			testkit.ValidateHTTP(t, "PluginManagementSnapshot", raw)
			valid := len(snapshot.Items) == expectedItems && snapshot.RestartRequired == restartRequired
			for _, p := range snapshot.Items {
				if isPlaybackEffect(p.PluginID) {
					t.Fatalf("server discovered a playback-device effect: %s", p.PluginID)
				}
				if p.Builtin != nil {
					valid = valid && p.Execution == "builtin" && !p.StateMutable && len(p.Instances) == 0
					continue
				}
				if p.Storage != nil {
					valid = valid && p.Required && !p.StateMutable && p.Storage.RuntimeState == "ready" && len(p.Instances) == 0
					continue
				}
				want := "ready"
				if p.PluginID == "musicfs.plugin.source.localfiles" || p.PluginID == "musicfs.plugin.content.cd_album" || p.PluginID == "musicfs.plugin.decoder.ffmpeg" {
					want = "pending_configuration"
				}
				if p.PluginID == "musicfs.plugin.decoder.ncm" {
					want = ncmState
					if restartRequired && len(p.Instances) == 1 {
						i := p.Instances[0]
						valid = valid && !p.ConfiguredEnabled && i.EffectiveEnabled && i.AcceptingNewWork && i.Reason != nil && *i.Reason == "RESTART_REQUIRED"
					}
				}
				valid = valid && len(p.Instances) == 1 && p.Instances[0].RuntimeState == want
				if len(p.Instances) == 1 && want == "pending_configuration" {
					i := p.Instances[0]
					valid = valid && !i.EffectiveEnabled && !i.AcceptingNewWork && i.Reason != nil && *i.Reason == "CONFIGURATION_REQUIRED"
				}
			}
			if valid {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("unexpected discovery states: %s", raw)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	check("ready", false)
	op := libraryManagementChange(t, c, "/api/v1/admin/plugins/musicfs.plugin.decoder.ncm/state", map[string]any{"enabled": false, "mode": "drain"})
	waitLibraryOperation(t, c, op.ID)
	if !op.RestartRequired {
		t.Fatal("saved plugin disable omitted restart requirement")
	}
	check("ready", true)
	stop()
	stop = startAudioYAMLServer(t, path, cfg, base)
	defer stop()
	c = login(t, base, cfg.AccessToken)
	check("disabled", false)
}
