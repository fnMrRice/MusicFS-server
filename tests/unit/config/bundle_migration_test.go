package config_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
)

func discoveredPlugin(t *testing.T, doc *config.Document, id string) config.Plugin {
	t.Helper()
	for _, plugin := range doc.Config.Plugins {
		if plugin.PluginID == id {
			return plugin
		}
	}
	t.Fatalf("plugin was not found: %s", id)
	return config.Plugin{}
}
