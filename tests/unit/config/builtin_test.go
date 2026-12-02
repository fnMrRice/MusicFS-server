package config_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"go.yaml.in/yaml/v3"
)

func TestExplicitPluginListKeepsSelectionAndAccountSettings(t *testing.T) {
	raw := `plugins:
  - pluginId: musicfs.plugin.source.netease
    instances:
      - instanceId: existing-account
        name: Saved account
        config: {}
`
	for _, discover := range []bool{false, true} {
		prefix := minimalYAML
		if discover {
			prefix += "pluginBundle: './missing-bundle'\n"
		}
		doc, err := parse(t, prefix+raw)
		if err != nil {
			t.Fatal(err)
		}
		p := discoveredPlugin(t, doc, "musicfs.plugin.source.netease")
		if !p.InProcess() || p.Enabled || len(p.Instances) != 1 {
			t.Fatalf("old plugin selection changed: %+v", p)
		}
		i := p.Instances[0]
		if i.Enabled || i.InstanceID != instanceid.Canonical("existing-account") || i.Name != "Saved account" {
			t.Fatalf("saved account settings changed: %+v", i)
		}
		if !discover && len(doc.Config.Plugins) != 2 {
			t.Fatal("explicit selection silently added accounts or dependencies")
		}
		discoveredPlugin(t, doc, cdalbum.PluginID)
	}
	for _, raw := range []string{"plugins: []\n", "plugins: []\nmetadata: {automatic: {enabled: false}}\n"} {
		doc, err := parse(t, minimalYAML+raw)
		if err != nil || len(doc.Config.Plugins) != 1 {
			t.Fatalf("empty selection should only include the CD content plugin: %v", err)
		}
		discoveredPlugin(t, doc, cdalbum.PluginID)
	}
}

func TestBuiltinReadinessDoesNotRequirePluginExecutables(t *testing.T) {
	raw := `plugins:
  - pluginId: musicfs.plugin.decoder.ncm
    enabled: true
    instances:
      - instanceId: d1971de9-e153-57c6-ac53-82dfb631da0b
        enabled: true
        config: {}
  - pluginId: musicfs.plugin.source.netease
    enabled: true
    instances:
      - instanceId: a5e47aac-f949-5e45-9709-f28a0d8443df
        enabled: true
        config: {}
  - pluginId: musicfs.plugin.source.localfiles
    enabled: true
    instances:
      - instanceId: b1548e96-3081-5c9c-8376-bf290e369d51
        enabled: true
        config: {}
  - pluginId: musicfs.plugin.decoder.ffmpeg
    enabled: true
    instances:
      - instanceId: 7edbaa88-7094-5657-ac43-37c118ef4f77
        enabled: true
        config: {}
`
	doc, err := parse(t, minimalYAML+raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Config.Plugins) != 5 {
		t.Fatal("explicit builtin selection was expanded")
	}
	for _, p := range doc.Config.Plugins {
		wantPending := p.PluginID == "musicfs.plugin.source.localfiles" || p.PluginID == "musicfs.plugin.content.cd_album" || p.PluginID == "musicfs.plugin.decoder.ffmpeg"
		if p.InProcess() != (p.PluginID != "musicfs.plugin.source.localfiles") || len(p.Args) != 0 || p.Pending(p.Instances[0]) != wantPending || p.CanStart(p.Instances[0]) == wantPending {
			t.Fatalf("builtin readiness confused tools with plugin programs: %+v", p)
		}
	}
	for _, mode := range []string{"process", "native", "sandbox", "unknown"} {
		changed := strings.Replace(raw, "pluginId: musicfs.plugin.decoder.ncm\n", "pluginId: musicfs.plugin.decoder.ncm\n    execution: "+mode+"\n", 1)
		for _, bundle := range []string{"", "pluginBundle: ''\n"} {
			if _, err := parse(t, minimalYAML+bundle+changed); err == nil {
				t.Fatal("invalid external execution was accepted")
			}
		}
	}
	var input any
	if err := yaml.Unmarshal([]byte(minimalYAML+raw), &input); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(input)
	if err := configurationSchema(t).Validate(testkit.DecodeJSON(t, body)); err != nil {
		t.Fatalf("editor schema rejected builtin configuration: %v", err)
	}
}

func TestCDRipUsesTheContentPluginInstance(t *testing.T) {
	defaultID := instanceid.Canonical("cdrip")
	for _, tc := range []struct {
		name, definition         string
		enabled, instanceEnabled bool
		instanceID               string
	}{
		{"implicit", "plugins: []\n", true, true, defaultID},
		{"no instances field", "plugins: [{pluginId: " + cdalbum.PluginID + ", enabled: true}]\n", true, true, defaultID},
		{"empty instances", "plugins: [{pluginId: " + cdalbum.PluginID + ", enabled: true, instances: []}]\n", true, true, defaultID},
		{"disabled plugin", "plugins: [{pluginId: " + cdalbum.PluginID + ", enabled: false, instances: []}]\n", false, true, defaultID},
		{"disabled instance", "plugins: [{pluginId: " + cdalbum.PluginID + ", enabled: true, instances: [{instanceId: chosen, enabled: false, config: {}}]}]\n", true, false, instanceid.Canonical("chosen")},
		{"reserved instance ID", "plugins: [{pluginId: musicfs.plugin.source.netease, instances: [{instanceId: " + defaultID + ", config: {}}]}]\n", true, true, instanceid.Canonical("cdrip-builtin")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := parse(t, minimalYAML+tc.definition)
			if err != nil {
				t.Fatal(err)
			}
			p := discoveredPlugin(t, doc, cdalbum.PluginID)
			if p.Enabled != tc.enabled || len(p.Instances) != 1 || p.Instances[0].Enabled != tc.instanceEnabled || p.Instances[0].InstanceID != tc.instanceID {
				t.Fatalf("unexpected CD plugin or instance: %+v", p)
			}
			if !p.Instances[0].PendingConfiguration {
				t.Fatal("CD directory should be configurable before its first selection")
			}
		})
	}
	c := config.Config{Plugins: []config.Plugin{{PluginID: cdalbum.PluginID, Enabled: false}}}
	c.NormalizeRuntime()
	c.NormalizeRuntime()
	if len(c.Plugins) != 1 || c.Plugins[0].Enabled || len(c.Plugins[0].Instances) != 1 || c.Plugins[0].Instances[0].InstanceID != defaultID {
		t.Fatalf("normalizing a direct config did not preserve CD selection: %+v", c.Plugins)
	}
	doc, err := parse(t, minimalYAML)
	if err != nil {
		t.Fatal(err)
	}
	doc.Config.Plugins = []config.Plugin{{PluginID: cdalbum.PluginID, Enabled: true, Instances: []config.Instance{{InstanceID: defaultID, Enabled: true}}}}
	if err := doc.Config.Validate(); err != nil {
		t.Fatalf("direct startup rejected a CD instance waiting for a directory: %v", err)
	}
}

func TestOmittedPluginListDiscoversBuiltinCatalogWithoutFiles(t *testing.T) {
	doc, err := parse(t, minimalYAML)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Config.Plugins) != 9 {
		t.Fatal("builtin catalog was not discovered")
	}
	for _, p := range doc.Config.Plugins {
		if p.InProcess() != (p.PluginID != "musicfs.plugin.source.localfiles") || len(p.Args) != 0 || !p.Enabled || len(p.Instances) != 1 || !p.Instances[0].Enabled {
			t.Fatalf("discovered builtin needs a plugin process: %+v", p)
		}
	}
}

func TestStorageExecutionMatchesEffectiveBackend(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, settings string
		valid          bool
	}{
		{"custom worker cannot claim builtin", "{backend: plugin, execution: builtin, executable: './custom-storage', sha256: '" + digest + "'}", false},
		{"sqlite cannot claim process", "{backend: sqlite, execution: process}", false},
		{"default sqlite cannot claim process", "{execution: process}", false},
		{"explicit external worker", "{backend: plugin, execution: process, executable: './custom-storage', sha256: '" + digest + "'}", false},
		{"explicit builtin sqlite", "{backend: sqlite, execution: builtin}", false},
		{"official legacy sqlite migration", "{backend: plugin, execution: builtin, executable: './MusicFS-Plugin-Storage-SQLite.EXE', sha256: '" + digest + "'}", false},
		{"official bundle migration", "{backend: plugin, execution: builtin, executable: './musicfs-plugins', args: ['--plugin=storage-sqlite'], sha256: '" + digest + "'}", false},
		{"wrong bundle selector", "{backend: plugin, execution: builtin, executable: './musicfs-plugins', args: ['--plugin=netease'], sha256: '" + digest + "'}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := minimalYAML + "plugins: []\nstorage: " + tc.settings + "\n"
			_, err := parse(t, raw)
			if (err == nil) != tc.valid {
				t.Fatalf("loader validity differs: %v", err)
			}
			var input any
			if err := yaml.Unmarshal([]byte(raw), &input); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(input)
			if err := configurationSchema(t).Validate(testkit.DecodeJSON(t, body)); (err == nil) != tc.valid {
				t.Fatalf("schema validity differs: %v", err)
			}
		})
	}
}
