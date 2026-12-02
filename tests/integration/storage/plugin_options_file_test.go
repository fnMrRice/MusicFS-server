package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginsettings"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestPluginOptionFileSharedBySettingsAndRuntime(t *testing.T) {
	const id = "test.plugin.settings"
	dir := t.TempDir()
	fields := func(key, kind string, value any) pluginproto.SettingDeclaration {
		return pluginproto.SettingDeclaration{ID: key, Name: map[string]string{"common": key}, Description: map[string]string{"common": key}, Type: kind, Default: value}
	}
	choice := fields("formats", "multiselection", []string{})
	choice.Selections = []string{"flac", "mp3"}
	identity := &pluginproto.PluginIdentity{ID: id, IdentityOptions: pluginproto.IdentityOptions{Preference: []pluginproto.SettingDeclaration{choice, fields("count", "number", 1)}, Configuration: []pluginproto.SettingDeclaration{fields("label", "text", "default")}}}
	cfg := config.Config{DataRoot: dir}
	cfg.PluginOptions = config.NewPluginOptionFiles(cfg)
	provider := settings.BindDeclaration(settings.Provider{ID: id, Schema: pluginsettings.Schema{Revision: "r1"}}, identity)
	if err := cfg.PluginOptions.Register(identity); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plugin-config", id+".yaml")
	if err := os.WriteFile(path, []byte("revision: 2\npreference:\n  formats: [mp3, flac, mp3]\n  count: 2\nconfiguration:\n  label: deployed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	api := settings.New(cfg.PluginOptions, provider)
	ctx := context.Background()
	page, err := api.Read(ctx, "admin", id)
	if err != nil || page.Values["label"] != "deployed" || !slices.Equal(page.Values["formats"].([]string), []string{"mp3", "flac"}) {
		t.Fatal(page, err)
	}
	revision := int64(2)
	request := settings.Request{SchemaRevision: "r1", ExpectedRevision: &revision, Values: settings.Values{"label": "changed"}}
	if _, err = api.Update(ctx, "admin", id, request); err == nil {
		t.Fatal("accepted read-only setting")
	}
	request.Values = settings.Values{"count": 1.5}
	if _, err = api.Update(ctx, "admin", id, request); err == nil {
		t.Fatal("accepted fractional integer")
	}
	request.Values = settings.Values{"formats": []any{"flac", "mp3", "flac"}, "count": 4}
	page, err = api.Update(ctx, "admin", id, request)
	if err != nil || page.Revision != 3 {
		t.Fatal(page, err)
	}
	// 模拟重新启动，插件读取和网页渲染必须取得同一份归一化值。
	cfg.PluginOptions = config.NewPluginOptionFiles(cfg)
	if err := cfg.PluginOptions.Register(identity); err != nil {
		t.Fatal(err)
	}
	p, c, err := cfg.PluginValues(ctx, id)
	if err != nil || !slices.Equal(p["formats"].([]string), []string{"flac", "mp3"}) || p["count"] != float64(4) || c["label"] != "deployed" {
		t.Fatal(p, c, err)
	}
	if _, err := cfg.PluginOptions.PutPluginSettings(ctx, "admin", id, 2, p); err == nil {
		t.Fatal("accepted old revision")
	}
	if _, err := cfg.PluginOptions.GetPluginSettings(ctx, "other", id); err == nil {
		t.Fatal("accepted unrelated owner")
	}
}
