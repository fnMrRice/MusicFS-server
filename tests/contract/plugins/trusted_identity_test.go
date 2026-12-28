package plugins_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

func TestPluginTypesAreIndependentOfProtocolRoleAndDirectoryAccess(t *testing.T) {
	for _, tc := range []struct {
		id    string
		types []string
	}{
		{"musicfs.plugin.source.localfiles", []string{"music-source"}},
		{"musicfs.plugin.source.bilibili", []string{"music-source"}},
		{"musicfs.plugin.source.netease", []string{"music-source"}},
		{"musicfs.plugin.source.applemusic", []string{"music-source"}},
		{"musicfs.plugin.source.qqmusic", []string{"music-source"}},
		{"musicfs.plugin.content.cd_album", []string{"music-source", "content-type"}},
		{"musicfs.plugin.decoder.ffmpeg", []string{"audio-codec"}},
		{"musicfs.plugin.decoder.ncm", []string{"audio-codec"}},
		{"musicfs.scraper.local", []string{"scraper"}},
		{"musicfs.plugin.analysis.chromaprint", []string{"audio-analysis"}},
		{"musicfs.plugin.matching.standard", []string{"audio-analysis"}},
		{"musicfs.plugin.tags.flac", []string{"metadata"}},
		{"musicfs.plugin.transform.thumbnail", []string{"metadata"}},
		{"musicfs.plugin.storage.sqlite", []string{"database"}},
		{"musicfs.plugin.storage.postgres", []string{"database"}},
		{"musicfs.dsp.gain", []string{"audio-dsp"}},
	} {
		p := pluginconfig.Identity(tc.id)
		if err := p.Validate(tc.id); err != nil || !slices.Equal(p.Types, tc.types) {
			t.Fatalf("incorrect types for %s: %+v, %v", tc.id, p, err)
		}
		directory := pluginconfig.SupportsDirectories(tc.id)
		if directory != slices.Contains(p.Features, "directory-source") {
			t.Fatalf("incorrect directory feature for %s", tc.id)
		}
		readerManaged := pluginconfig.Directories(tc.id) == pluginconfig.ReaderDirectories
		if readerManaged != slices.Contains(p.Features, "reader-directories") {
			t.Fatalf("reader directory hint disagrees with trusted policy for %s", tc.id)
		}
		raw, err := json.Marshal(p)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &fields) != nil {
			t.Fatalf("cannot serialize plugin %s", tc.id)
		}
		if _, present := fields["features"]; present != directory {
			t.Fatalf("unexpected features field for %s: %s", tc.id, raw)
		}
		for _, permission := range []string{"resource.file.read", "resource.directory.list", "database.write"} {
			if p.Permission.Requests(permission) != directory {
				t.Fatalf("incorrect directory permission %s for %s", permission, tc.id)
			}
		}
	}
	p := pluginconfig.Identity("musicfs.plugin.source.localfiles")
	for _, invalid := range []string{"provider", "audio", "online-source", "directory-source", "unregistered-type"} {
		p.Types = []string{invalid}
		if p.Validate(p.ID) == nil {
			t.Fatalf("accepted non-business plugin type %s", invalid)
		}
	}
}

func TestWorkerIdentityMustMatchTrustedDeclaration(t *testing.T) {
	id := "musicfs.plugin.source.localfiles"
	manifest := pluginproto.Manifest{Plugin: pluginconfig.Identity(id), PluginVersion: pluginconfig.Version(id), ProtocolVersion: pluginproto.ProtocolVersion, Roles: []string{"provider"}, SourceType: pluginproto.SourceLocal, MaxMessageBytes: 1024, MaxPageItems: 10}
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
		return pluginconfig.ValidateManifest(decoded, id, "provider")
	}
	if err := check(t, manifest); err != nil {
		t.Fatal(err)
	}
	if err := pluginconfig.ValidateManifest(manifest, "musicfs.plugin.content.cd_album", "provider"); err == nil {
		t.Fatal("worker claimed another registered provider's identity")
	}
	raw, err := json.Marshal(manifest)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil {
		t.Fatal("cannot encode manifest")
	}
	if _, present := fields["pluginId"]; present {
		t.Fatal("manifest duplicated the plugin identity")
	}
	fields["pluginId"] = json.RawMessage(`"musicfs.plugin.source.localfiles"`)
	old, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(old, new(pluginproto.Manifest)) == nil {
		t.Fatal("manifest accepted the obsolete top-level identity")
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
