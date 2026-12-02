package e2e_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
)

func assertLocalMusicProvider(t *testing.T, c *client, instance, availability string) {
	t.Helper()
	var providers struct{ Items []library.Provider }
	expectResponse(t, c, "GET", "/api/v1/provider-instances", nil, "", 200, &providers)
	count := 0
	for _, p := range providers.Items {
		if p.Plugin == nil || p.Plugin.ID != "musicfs.plugin.source.localfiles" {
			continue
		}
		count++
		if p.ID != instance || p.Availability != availability {
			t.Fatalf("unexpected local provider: %s (%s)", p.ID, p.Availability)
		}
	}
	if count != 1 {
		t.Fatalf("expected one local music provider, got %d", count)
	}
}

// disableLocalLyricsImport 仅由不验证自动歌词导入的测试显式调用，保留生产环境的依赖校验。
func disableLocalLyricsImport(cfg *config.Config) {
	for p := range cfg.Plugins {
		plugin := &cfg.Plugins[p]
		if plugin.PluginID != "musicfs.plugin.source.localfiles" {
			continue
		}
		for i := range plugin.Instances {
			instance := &plugin.Instances[i]
			if instance.ImportDefaults == nil {
				instance.ImportDefaults = &pluginproto.ImportOverrides{}
			}
			disabled := false
			instance.ImportDefaults.ImportLyrics = &disabled
		}
	}
}
