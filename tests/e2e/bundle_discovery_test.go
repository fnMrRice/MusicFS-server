package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

// 对照各注册表的并集检查管理清单，兼任内容类型和目录来源的插件只能出现一次。
func bundledPluginIDs() map[string]bool {
	ids := map[string]bool{}
	for _, d := range pluginconfig.DefaultInstances() {
		ids[d.PluginID] = true
	}
	for _, d := range plugincontrol.BuiltinCatalog() {
		ids[d.PluginID] = true
	}
	for _, d := range storage.Drivers() {
		ids[d.Identity.ID] = true
	}
	return ids
}

func TestBundledPluginsAutostartPendingAndPersistedDisable(t *testing.T) {
	cfg, base := yamlServiceConfig(t)
	// 模拟发布包的目录和编译期摘要。即使目录尚未配置，启用的插件也必须通过启动校验。
	module, digest := testkit.InstallLocalFilesArtifact(t)
	cfg.PluginBundle = filepath.Dir(module)
	previous := bundledplugin.LocalFilesWasmSHA256
	bundledplugin.LocalFilesWasmSHA256 = digest
	t.Cleanup(func() { bundledplugin.LocalFilesWasmSHA256 = previous })

	path := writeYAMLConfiguration(t, cfg)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟只部署随包目录、未列出具体插件的场景。
	raw = bytes.Replace(raw, []byte("plugins: []\n"), nil, 1)
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	stop := startAudioYAMLServer(t, path, cfg, base)
	c := login(t, base, cfg.AccessToken)
	expected := bundledPluginIDs()
	check := func(ncmState string, restartRequired bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; {
			code, raw, _ := c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
			var snapshot plugincontrol.Snapshot
			if code != 200 || json.Unmarshal(raw, &snapshot) != nil {
				t.Fatalf("plugins: %d %s", code, raw)
			}
			testkit.ValidateHTTP(t, "PluginManagementSnapshot", raw)
			valid := len(snapshot.Items) == len(expected) && snapshot.RestartRequired == restartRequired
			seen := make(map[string]bool, len(snapshot.Items))
			for _, p := range snapshot.Items {
				if !expected[p.Plugin.ID] || seen[p.Plugin.ID] {
					t.Fatalf("unknown or duplicate plugin: %s", p.Plugin.ID)
				}
				seen[p.Plugin.ID] = true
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
