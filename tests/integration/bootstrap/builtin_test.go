package bootstrap_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/app/bootstrap"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"github.com/google/uuid"
)

func TestServerStartsSourcesUsingDeclaredImplementations(t *testing.T) {
	cfg := serverConfig(t)
	music := t.TempDir()
	cfg.ResourceLocations = config.ResourceLocations{{ID: "music", Protocol: "file", Root: music}}
	for _, id := range []string{"musicfs.plugin.source.localfiles", "musicfs.plugin.content.cd_album", "musicfs.plugin.decoder.ncm", "musicfs.scraper.local", "musicfs.plugin.source.netease", "musicfs.plugin.source.qqmusic", "musicfs.plugin.source.applemusic", "musicfs.plugin.source.bilibili"} {
		instance := config.Instance{InstanceID: uuid.NewString(), Enabled: true}
		if id == "musicfs.plugin.source.localfiles" || id == "musicfs.plugin.content.cd_album" {
			instance.Config.MusicRoots = []config.MusicRoot{{ID: "music", Name: "Music", Path: "resource://music"}}
		}
		plugin := config.Plugin{PluginID: id, Enabled: true, Instances: []config.Instance{instance}}
		if id == "musicfs.plugin.source.localfiles" {
			image, digest := testkit.LocalFilesArtifact(t)
			plugin.Executable, plugin.SHA256 = filepath.Join(t.TempDir(), "localfiles.wasm"), digest
			if err := os.WriteFile(plugin.Executable, image, 0600); err != nil {
				t.Fatal(err)
			}
		}
		cfg.Plugins = append(cfg.Plugins, plugin)
	}
	base, stop := serve(t, cfg, bootstrap.ServeOptions{})
	defer stop()
	var snapshot plugincontrol.Snapshot
	if status := readJSON(t, base, "/api/v1/admin/plugins", browserCookie(t, base, cfg.AccessToken), &snapshot); status != 200 {
		t.Fatal(status)
	}
	seen := map[string]bool{}
	for _, p := range snapshot.Items {
		if seen[p.PluginID] {
			t.Fatal("duplicate plugin in management snapshot", p.PluginID)
		}
		seen[p.PluginID] = true
		if p.PluginID == "musicfs.plugin.content.cd_album" && (p.Plugin == nil || !slices.Contains(p.Plugin.Features, "content-type") ||
			!slices.Contains(p.Plugin.Features, "music-source") || len(p.Instances) != 1 || p.Instances[0].Role != "provider" || !p.StateMutable) {
			t.Fatal("CD plugin must own both the content type and the configurable source", p)
		}
		if p.Storage != nil {
			if p.Storage.Mode != "builtin" || p.Storage.RuntimeState != "ready" {
				t.Fatal("storage left the main process", p.Storage)
			}
			continue
		}
		if p.Execution != "native" && !(p.PluginID == "musicfs.plugin.source.localfiles" && p.Execution == "sandbox") {
			t.Fatal("unexpected plugin execution declaration", p.PluginID)
		}
		for _, i := range p.Instances {
			if i.RuntimeState != "ready" {
				t.Fatal("declared plugin implementation did not become ready", p.PluginID, i.RuntimeState, i.Reason)
			}
		}
	}
	if seen["musicfs.plugin.content.music"] {
		t.Fatal("plugin management listed the retired music content type")
	}
	for _, id := range []string{
		"musicfs.plugin.analysis.chromaprint", "musicfs.plugin.tags.flac", "musicfs.plugin.matching.standard", "musicfs.plugin.transform.thumbnail",
		"musicfs.plugin.content.cd_album", "musicfs.plugin.content.asmr", "musicfs.plugin.content.radio",
	} {
		if !seen[id] {
			t.Fatal("missing builtin plugin", id)
		}
	}
}
