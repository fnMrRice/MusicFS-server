package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/state"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

func TestLocalMusicIgnoresFormerDirectoryGrants(t *testing.T) {
	const plugin = "musicfs.plugin.source.localfiles"
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	music := filepath.Join(profile, "Music")
	if err := os.Mkdir(music, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	cfg.Plugins = []config.Plugin{{PluginID: plugin, Enabled: true, Instances: []config.Instance{{InstanceID: instance, Enabled: true}}}}
	// 旧的探测记录与系统音乐目录都不能成为本地音乐的读取授权。
	db, err := state.Open(t.Context(), config.PluginDatabasePath(cfg), plugin, instance)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(config.Permissions{ReadDirectories: []string{music}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.CompareAndSet(t.Context(), pluginproto.StateRequest{Key: "host-default-read-directories", Value: saved})
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("initialize saved directory grants: %v, %v", err, closeErr)
	}
	stop := startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	defer stop()
	c := login(t, base, cfg.AccessToken)
	assertDefaultLocalPending(t, c)
	const prefix = "/api/v1/admin/plugin-instances/" + instance
	code, raw, _ := c.request(t, "GET", prefix+"/directories", nil, "")
	var dirs plugincontrol.Directories
	if code != 200 || json.Unmarshal(raw, &dirs) != nil || len(dirs.Items) != 0 {
		t.Fatalf("source discovered directory grants: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", prefix+"/directories?path="+url.QueryEscape(music), nil, "")
	if code != 403 || !bytes.Contains(raw, []byte("ACCESS_DENIED")) {
		t.Fatalf("former local grant was accessible: %d %s", code, raw)
	}
}

func assertDefaultLocalPending(t *testing.T, c *client) {
	t.Helper()
	code, raw, _ := c.request(t, "GET", "/api/v1/admin/plugin-instances/b1548e96-3081-5c9c-8376-bf290e369d51/configuration", nil, "")
	var settings plugincontrol.Configuration
	if code != 200 || json.Unmarshal(raw, &settings) != nil || len(settings.Roots) != 0 {
		t.Fatalf("default permission created roots without a selection: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
	if code != 200 || !bytes.Contains(raw, []byte(`"pending_configuration"`)) {
		t.Fatalf("empty local provider was not pending: %d %s", code, raw)
	}
}
