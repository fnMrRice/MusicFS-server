package plugins_test

import (
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

func TestWorkerIdentityMustMatchTrustedDeclaration(t *testing.T) {
	id := "musicfs.plugin.source.localfiles"
	manifest := pluginproto.Manifest{PluginID: id, Plugin: pluginconfig.Identity(id), PluginVersion: pluginconfig.Version(id), ProtocolVersion: pluginproto.ProtocolVersion, Roles: []string{"provider"}, SourceType: pluginproto.SourceLocal, MaxMessageBytes: 1024, MaxPageItems: 10}
	check := func(t *testing.T, m pluginproto.Manifest) error {
		t.Helper()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var decoded pluginproto.Manifest
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return err
		}
		return pluginconfig.ValidateManifest(decoded, "provider")
	}
	if err := check(t, manifest); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*pluginproto.PluginIdentity){
		"native replacement": func(p *pluginproto.PluginIdentity) { p.Execution = "native" },
		"additional type":    func(p *pluginproto.PluginIdentity) { p.Types = append(p.Types, "database") },
		"additional grant": func(p *pluginproto.PluginIdentity) {
			p.Permission.Requires = append(p.Permission.Requires, pluginproto.PermissionRequirement{Name: "resource.file.write", Required: true})
		},
		"changed translation": func(p *pluginproto.PluginIdentity) { p.LocalizedNames["zh"] = "其他" },
	} {
		t.Run(name, func(t *testing.T) {
			m := manifest
			m.Plugin = manifest.Plugin.Clone()
			change(m.Plugin)
			if check(t, m) == nil {
				t.Fatal("worker replaced trusted declaration")
			}
		})
	}
}
