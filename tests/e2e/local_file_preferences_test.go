package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
	"go.yaml.in/yaml/v3"
)

func TestLocalFileDirectoryPreferences(t *testing.T) {
	cfg, base := yamlServiceConfig(t)
	cfg.Plugins = []config.Plugin{}
	serverPath := writeYAMLConfiguration(t, cfg)
	library := pluginproto.DirectoryRoot{ID: "library", Path: t.TempDir()}
	output := pluginproto.DirectoryRoot{ID: "output", Path: t.TempDir()}
	shared := pluginproto.DirectoryRoot{ID: "shared", Path: t.TempDir()}
	values := func(read, write []pluginproto.DirectoryRoot) settings.Values {
		return settings.Values{"readRoots": read, "writeRoots": write}
	}
	original := values([]pluginproto.DirectoryRoot{library}, []pluginproto.DirectoryRoot{output})
	initial, err := yaml.Marshal(map[string]any{"preference": original, "revision": 3})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.DataRoot, "plugin-config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, local.PluginID+".yaml"), initial, 0600); err != nil {
		t.Fatal(err)
	}
	stop := startAudioYAMLServer(t, serverPath, cfg, base)
	c := login(t, base, cfg.AccessToken)
	checkList := func(got, want settings.Values) {
		t.Helper()
		for _, key := range []string{"readRoots", "writeRoots"} {
			encoded, err := json.Marshal(got[key])
			expected, err2 := json.Marshal(want[key])
			if err != nil || err2 != nil || !bytes.Equal(encoded, expected) {
				t.Fatalf("%s: got %s, want %s", key, encoded, expected)
			}
		}
	}
	read := func(revision int64, want settings.Values) settings.Page {
		t.Helper()
		page := readPluginSettings(t, c, local.PluginID)
		if page.Revision != revision {
			t.Fatalf("settings revision: got %d, want %d", page.Revision, revision)
		}
		checkList(page.Values, want)
		item := pluginDisplaySnapshot(t, c)[local.PluginID]
		if !item.SettingsAvailable || item.Plugin == nil || item.Runtime == nil || len(item.Plugin.Preference) != 2 {
			t.Fatal("missing directory preferences in management response")
		}
		checkList(item.Runtime.Preference, want)
		for _, field := range page.Schema.Fields {
			if (field.Key == "readRoots" || field.Key == "writeRoots") && (field.ReadOnly || field.Type != "directoryList") {
				t.Fatalf("invalid directory editor: %+v", field)
			}
		}
		return page
	}
	initialPage := read(3, original)
	save := func(revision int64, next settings.Values, status int) {
		t.Helper()
		q := settings.Request{ExpectedRevision: &revision, SchemaRevision: initialPage.Schema.Revision, Values: next}
		code, body, _ := c.request(t, "PUT", "/api/v1/plugin-settings/"+local.PluginID, q, "")
		if code != status {
			t.Fatalf("save: got %d, want %d: %s", code, status, body)
		}
	}

	cfg.SourcePath = serverPath
	cfg.PluginOptions = config.NewPluginOptionFiles(cfg)
	if err := cfg.PluginOptions.Register((local.Plugin{}).Identity()); err != nil {
		t.Fatal(err)
	}
	// 同一消费实例贯穿整个编辑流程，验证已有服务的权限会在保存后立即收紧或放开。
	allowed := []string{"library", "output", "shared"}
	fs := cfg.Files("musicfs.plugin.source.localfiles", config.Instance{FileAccess: config.FileAccess{ReadRoots: allowed, WriteRoots: allowed}})
	check := func(id string, write, granted bool) {
		t.Helper()
		_, err := fs.Resolve(t.Context(), id, write)
		if granted && err != nil || !granted && pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
			t.Fatalf("root %s, write=%v, granted=%v: %v", id, write, granted, err)
		}
	}
	check("library", true, false)
	check("output", false, false)
	check("shared", false, false)
	both := values([]pluginproto.DirectoryRoot{library, shared}, []pluginproto.DirectoryRoot{output, shared})
	// 请求正文超过普通 JSON 表单的 64 KiB，重复项由服务端合并后回显。
	repeated := make([]pluginproto.DirectoryRoot, 4096)
	for index := range repeated {
		repeated[index] = shared
	}
	save(3, values(append([]pluginproto.DirectoryRoot{library}, repeated...), []pluginproto.DirectoryRoot{output, shared}), 200)
	read(4, both)
	check("shared", false, true)
	check("shared", true, true)
	save(3, original, 409)
	save(4, values([]pluginproto.DirectoryRoot{shared}, []pluginproto.DirectoryRoot{{ID: shared.ID, Path: output.Path}}), 400)
	save(4, values([]pluginproto.DirectoryRoot{}, []pluginproto.DirectoryRoot{{ID: "private", Path: cfg.DataRoot}}), 400)
	read(4, both)

	remaining := values([]pluginproto.DirectoryRoot{shared}, []pluginproto.DirectoryRoot{})
	save(4, remaining, 200)
	check("shared", false, true)
	check("shared", true, false)
	check("library", false, false)
	check("output", true, false)
	stop()
	startAudioYAMLServer(t, serverPath, cfg, base)
	c = login(t, base, cfg.AccessToken)
	read(5, remaining)
}
