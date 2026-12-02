package bootstrap_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/src/app/bootstrap"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"github.com/google/uuid"
)

func TestInvalidIdleDatabaseConfigurationIsIsolated(t *testing.T) {
	cfg := serverConfig(t)
	directory := filepath.Join(cfg.DataRoot, "plugin-config")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "musicfs.plugin.storage.postgres"
	path := filepath.Join(directory, id+".yaml")
	const invalid = "configuration:\n  password: fixture-secret\n"
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	base, stop := serve(t, cfg, bootstrap.ServeOptions{})
	defer stop()
	cookie := browserCookie(t, base, cfg.AccessToken)
	fetch := func(pluginID string) plugincontrol.Plugin {
		t.Helper()
		var snapshot plugincontrol.Snapshot
		if status := readJSON(t, base, "/api/v1/admin/plugins", cookie, &snapshot); status != 200 {
			t.Fatalf("plugin inventory status = %d", status)
		}
		for _, item := range snapshot.Items {
			if item.Plugin.ID == pluginID {
				return item
			}
		}
		t.Fatal("missing database plugin", pluginID)
		return plugincontrol.Plugin{}
	}
	item := fetch(id)
	if item.Storage == nil || item.Storage.Selected || item.Storage.ConfigurationError != "INVALID_CONFIGURATION" || item.SettingsAvailable ||
		item.Runtime == nil || len(item.Runtime.Configuration) != 0 || len(item.Plugin.Configuration) == 0 {
		t.Fatal("invalid configuration must be isolated to its database", item)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
		t.Fatal("idle database configuration changed during startup", err)
	}
	if err := os.WriteFile(path, []byte("configuration:\n  host: pg.internal\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if item = fetch(id); item.Storage.ConfigurationError != "" || item.Runtime.Configuration["host"] != "pg.internal" || !item.SettingsAvailable {
		t.Fatal("corrected idle settings were not displayed", item)
	}
	const activeID = "musicfs.plugin.storage.sqlite"
	if err := os.WriteFile(filepath.Join(directory, activeID+".yaml"), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if item = fetch(activeID); !item.Storage.Selected || item.Storage.RuntimeState != "ready" || item.Storage.ConfigurationError != "INVALID_CONFIGURATION" || item.SettingsAvailable {
		t.Fatal("invalid manual edit hid the running database", item)
	}
}

func TestServerStartsSourcesUsingDeclaredImplementations(t *testing.T) {
	cfg := serverConfig(t)
	music := t.TempDir()
	cfg.ResourceLocations = config.ResourceLocations{{ID: "music", Protocol: "file", Root: music}}
	optionsDir := filepath.Join(cfg.DataRoot, "plugin-config")
	if err := os.MkdirAll(optionsDir, 0700); err != nil {
		t.Fatal(err)
	}
	options := "preference:\n  readRoots: [{id: music, path: " + strconv.Quote(music) + "}]\n"
	if err := os.WriteFile(filepath.Join(optionsDir, local.PluginID+".yaml"), []byte(options), 0600); err != nil {
		t.Fatal(err)
	}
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
		if seen[p.Plugin.ID] {
			t.Fatal("duplicate plugin in management snapshot", p.Plugin.ID)
		}
		seen[p.Plugin.ID] = true
		if p.Plugin.ID == "musicfs.plugin.content.cd_album" && (p.Plugin == nil || !slices.Contains(p.Plugin.Types, "content-type") ||
			!slices.Contains(p.Plugin.Types, "music-source") || len(p.Instances) != 1 || p.Instances[0].Role != "provider" || !p.StateMutable) {
			t.Fatal("CD plugin must own both the content type and the configurable source", p)
		}
		if p.Storage != nil {
			want := "idle"
			if p.Storage.Backend == "sqlite" {
				want = "ready"
			}
			if p.Storage.Selected != (p.Storage.Backend == "sqlite") || p.Storage.RuntimeState != want {
				t.Fatal("incorrect storage selection or health", p.Storage)
			}
			continue
		}
		if p.Plugin.Execution != "native" && !(p.Plugin.ID == "musicfs.plugin.source.localfiles" && p.Plugin.Execution == "sandbox") {
			t.Fatal("unexpected plugin execution declaration", p.Plugin.ID)
		}
		for _, i := range p.Instances {
			if i.RuntimeState != "ready" {
				t.Fatal("declared plugin implementation did not become ready", p.Plugin.ID, i.RuntimeState, i.Reason)
			}
		}
	}
	if seen["musicfs.plugin.content.music"] {
		t.Fatal("plugin management listed the retired music content type")
	}
	for _, id := range []string{
		"musicfs.plugin.storage.sqlite", "musicfs.plugin.storage.postgres",
		"musicfs.plugin.analysis.chromaprint", "musicfs.plugin.tags.flac", "musicfs.plugin.matching.standard", "musicfs.plugin.transform.thumbnail",
		"musicfs.plugin.content.cd_album", "musicfs.plugin.content.asmr", "musicfs.plugin.content.radio",
	} {
		if !seen[id] {
			t.Fatal("missing builtin plugin", id)
		}
	}
}
