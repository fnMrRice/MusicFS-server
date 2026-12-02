package config_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestOfficialExampleEnablesBuiltinPluginsAndPreservesDisable(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "configs", "server.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(raw), "\r\n", "\n")
	for _, tc := range []struct {
		name, setting                  string
		pluginEnabled, instanceEnabled bool
	}{
		{"default", "", true, true},
		{"plugin disabled", "    enabled: true\n", false, true},
		{"instance disabled", "        enabled: true\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := source
			path := filepath.Join(t.TempDir(), "configs", "server.yaml")
			if tc.name != "default" {
				input += "pluginBundle: ../plugins\nplugins:\n  - pluginId: musicfs.plugin.source.localfiles\n    enabled: " + strconv.FormatBool(tc.pluginEnabled) + "\n    instances: [{instanceId: local, enabled: " + strconv.FormatBool(tc.instanceEnabled) + ", config: {}}]\n"
				input = string(testkit.DeploymentFixture(t, []byte(input), path))
			}
			document, err := config.ParseDocument([]byte(input), path, map[string]string{"ACCESS_TOKEN": "official-example-test-credential-only"})
			if err != nil {
				t.Fatal(err)
			}
			if len(document.Config.Plugins) != 9 {
				t.Fatal("official example changed the bundled plugin selection")
			}
			for _, plugin := range document.Config.Plugins {
				if plugin.InProcess() != (plugin.PluginID != "musicfs.plugin.source.localfiles") || len(plugin.Instances) != 1 {
					t.Fatalf("official example must use the registered implementation and one instance per plugin: %s", plugin.PluginID)
				}
				instance := plugin.Instances[0]
				wantPlugin, wantInstance := true, true
				if plugin.PluginID == "musicfs.plugin.source.localfiles" {
					wantPlugin, wantInstance = tc.pluginEnabled, tc.instanceEnabled
				}
				if plugin.Enabled != wantPlugin || instance.Enabled != wantInstance {
					t.Fatalf("unexpected enabled state for %s: plugin=%t instance=%t", plugin.PluginID, plugin.Enabled, instance.Enabled)
				}
				needsConfiguration := plugin.PluginID == "musicfs.plugin.source.localfiles" || plugin.PluginID == "musicfs.plugin.content.cd_album" || plugin.PluginID == "musicfs.plugin.decoder.ffmpeg"
				if instance.PendingConfiguration != needsConfiguration || plugin.Pending(instance) != (wantPlugin && wantInstance && needsConfiguration) || plugin.CanStart(instance) != (wantPlugin && wantInstance && !needsConfiguration) {
					t.Fatalf("unexpected startup readiness for %s", plugin.PluginID)
				}
			}
		})
	}
}
