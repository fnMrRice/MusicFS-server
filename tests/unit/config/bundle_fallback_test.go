package config_test

import "testing"

func TestBundledNamesNeverApproveAnExternalNativeProgram(t *testing.T) {
	for _, program := range []string{"musicfs-plugins", "musicfs-plugin-online", "musicfs-plugin-netease", "custom-worker"} {
		raw := minimalYAML + "plugins:\n  - pluginId: musicfs.plugin.source.netease\n    executable: '" + program + "'\n    instances: []\n"
		if _, err := parse(t, raw); err == nil {
			t.Fatalf("accepted replacement of a fixed native implementation: %s", program)
		}
	}
}
