package config_test

import (
	"strings"
	"testing"
)

func TestFullBundleDoesNotDiscoverDatabaseOrDSPAsOrdinaryPlugins(t *testing.T) {
	doc := discoveredDocument(t, "", []string{"musicfs-plugins", "musicfs-plugin-storage-sqlite", "musicfs-plugin-dsp-gain"})
	if len(doc.Config.Plugins) != 9 {
		t.Fatalf("ordinary discovery must contain five local and four online identities: %+v", doc.Config.Plugins)
	}
	for _, plugin := range doc.Config.Plugins {
		if strings.Contains(plugin.PluginID, "sqlite") || strings.Contains(plugin.PluginID, "dsp") {
			t.Fatalf("dedicated database/DSP protocol was added to ordinary discovery: %+v", plugin)
		}
	}
}
