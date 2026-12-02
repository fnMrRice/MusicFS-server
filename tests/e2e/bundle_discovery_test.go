package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/plugins/scraper/online"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/builtinplugins"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestBundledPluginsAutostartPendingAndPersistedDisable(t *testing.T) {
	cfg, base := yamlServiceConfig(t)

	path := writeYAMLConfiguration(t, cfg)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 省略列表会发现随包插件，显式空列表只启用管理员列出的插件。
	raw = bytes.Replace(raw, []byte("plugins: []\n"), nil, 1)
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	stop := startAudioYAMLServer(t, path, cfg, base)
	c := login(t, base, cfg.AccessToken)
	expectedItems := 12 + len(storage.Drivers()) + len(resourceplugins.Builtins()) + len(online.Catalog(http.DefaultClient, online.Credentials{})) + len(builtinplugins.ContentTypes())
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
				if isPlaybackEffect(p.Plugin.ID) {
					t.Fatalf("server discovered a playback-device effect: %s", p.Plugin.ID)
				}
				if p.Builtin != nil {
					valid = valid && p.Plugin.Execution == "native" && p.StateMutable == config.ResourcePlugin(p.Plugin.ID) && len(p.Instances) == 0
					continue
				}
				if p.Storage != nil {
					want := "idle"
					if p.Storage.Backend == "sqlite" {
						want = "ready"
					}
					valid = valid && p.Required && p.ConfiguredEnabled && !p.StateMutable && p.Storage.Selected == (p.Storage.Backend == "sqlite") && p.Storage.RuntimeState == want && len(p.Instances) == 0
					continue
				}
				want := "ready"
				if p.Plugin.ID == "musicfs.plugin.source.localfiles" || p.Plugin.ID == "musicfs.plugin.content.cd_album" || p.Plugin.ID == "musicfs.plugin.decoder.ffmpeg" {
					want = "pending_configuration"
				}
				if p.Plugin.ID == "musicfs.plugin.decoder.ncm" {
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
