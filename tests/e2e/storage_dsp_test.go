package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/storage/backup"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestSQLiteServerRestartAndPortableRestore(t *testing.T) {
	ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("set MUSICFS_FFMPEG and MUSICFS_FFPROBE for storage validation")
	}
	ctx := context.Background()
	music := t.TempDir()
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(music, "external.wav"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	cfg.Storage = config.StorageConfig{Backend: "sqlite"}
	testkit.SetLocalMusicDirectories(t, cfg.DataRoot, map[string]string{"local": music}, nil)
	cfg.Plugins = []config.Plugin{
		{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{InstanceID: instance, Enabled: true, Config: config.InstanceConfig{MusicRoots: []config.MusicRoot{{ID: "local", Name: "Music", Path: "local://local"}}}}}},
		{PluginID: "musicfs.plugin.decoder.ffmpeg", Enabled: true, Instances: []config.Instance{{InstanceID: "16b003e5-1bab-52bb-be10-0e83ec1c40ea", Enabled: true, Config: config.InstanceConfig{FFmpegPath: ffmpeg, FFprobePath: ffprobe}}}},
	}
	disableLocalLyricsImport(&cfg)
	path := writeYAMLConfiguration(t, cfg)
	if _, err = config.Load(path, map[string]string{"ACCESS_TOKEN": cfg.AccessToken}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(cfg.DataRoot); !os.IsNotExist(err) {
		t.Fatalf("configuration loading created storage before the data lock: %v", err)
	}
	stop := startAudioYAMLServer(t, path, cfg, base)
	c := login(t, base, cfg.AccessToken)
	track := scanNCM(t, c)["external.wav"]
	if track.ID == "" {
		t.Fatal("SQLite storage did not publish the scanned source")
	}
	request := playback.CreateRequest{SourceTrackID: track.ID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}, {MIME: "audio/mpeg", CanPlay: "probably"}}}}
	code, raw, _ := c.request(t, "POST", "/api/v1/playback/sessions", request, "external-storage-dsp-create")
	var description playback.Description
	if code != 201 || json.Unmarshal(raw, &description) != nil || description.DeliveryMode != "proxy" || description.DSPExecution != "client" || len(description.EffectiveProcessing) != 0 {
		t.Fatalf("unexpected effects on original output: HTTP %d %s", code, raw)
	}
	if data := readOriginalStream(t, c, description.StreamURL); !bytes.Equal(data, payload) {
		t.Fatal("SQLite storage changed the source audio")
	}
	stopManagedAudioPlayback(t, c, description.SessionID)
	op := libraryManagementChange(t, c, "/api/v1/admin/plugin-instances/"+instance+"/configuration", map[string]any{"name": "Persisted external provider"})
	waitLibraryOperation(t, c, op.ID)
	stop()

	statePath := config.PluginDatabasePath(cfg)
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	infoBefore, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := config.ReadDocument(path, map[string]string{"ACCESS_TOKEN": cfg.AccessToken})
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(statePath)
	infoAfter, statErr := os.Stat(statePath)
	if err != nil || statErr != nil || !bytes.Equal(before, after) || !infoBefore.ModTime().Equal(infoAfter.ModTime()) {
		t.Fatalf("read-only external configuration load modified private storage: %v %v", err, statErr)
	}
	if doc.Config.Plugins[0].Instances[0].Name != "Persisted external provider" {
		t.Fatal("read-only external state failed to load persisted configuration")
	}
	stop = startAudioYAMLServer(t, path, cfg, base)
	c = login(t, base, cfg.AccessToken)
	code, raw, _ = c.request(t, "GET", "/api/v1/source-tracks", nil, "")
	var page library.Page
	if code != 200 || json.Unmarshal(raw, &page) != nil || len(page.Items) != 1 || page.Items[0].ID != track.ID {
		t.Fatalf("SQLite storage lost source identity after restart: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", "/api/v1/admin/plugins", nil, "")
	var managed plugincontrol.Snapshot
	if code != 200 || json.Unmarshal(raw, &managed) != nil {
		t.Fatalf("management snapshot is unavailable: %d %s", code, raw)
	}
	assertStorageCannotBeDisabled(t, c, managed, "sqlite")
	stop()

	bundle, err := backup.Create(ctx, doc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restored, err := backup.Restore(ctx, bundle.Directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(restored.Configuration, map[string]string{"ACCESS_TOKEN": cfg.AccessToken})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Storage.Backend != "sqlite" || loaded.Storage.Executable != "" {
		t.Fatal("restore retained authority to execute SQLite storage")
	}
}

func assertStorageCannotBeDisabled(t *testing.T, c *client, managed plugincontrol.Snapshot, selected string) {
	t.Helper()
	seen := map[string]bool{}
	for _, plugin := range managed.Items {
		if plugin.Storage != nil {
			backend := plugin.Storage.Backend
			wantState := "idle"
			if backend == selected {
				wantState = "ready"
			}
			if seen[backend] || plugin.Plugin.ID != "musicfs.plugin.storage."+backend || !plugin.Required || !plugin.ConfiguredEnabled || plugin.StateMutable ||
				plugin.Plugin.Execution != "native" || plugin.Storage.Selected != (backend == selected) || plugin.Storage.RuntimeState != wantState ||
				plugin.Version != bundledplugin.Version(plugin.Plugin.ID) || len(plugin.Instances) != 0 {
				t.Fatalf("invalid mandatory storage status for %s: %+v", plugin.Plugin.ID, plugin.Storage)
			}
			seen[backend] = true
		}
		if plugin.Plugin.ID == "musicfs.dsp.gain" {
			t.Fatal("server advertises playback effects")
		}
	}
	if !seen["sqlite"] || !seen["postgres"] {
		t.Fatalf("missing database plugin: %v", seen)
	}
	for _, id := range []string{"musicfs.plugin.storage.postgres", "musicfs.plugin.storage.sqlite", "storage", "sqlite"} {
		request, err := http.NewRequest("PUT", c.base+"/api/v1/admin/plugins/"+id+"/state", strings.NewReader(`{"enabled":false,"mode":"force"}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", c.base)
		request.Header.Set("Content-Type", "application/json")

		request.Header.Set("Idempotency-Key", "cannot-disable-"+id)
		request.Header.Set("If-Match", `"`+managed.Revision+`"`)
		response, err := c.http.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		wantStatus, wantCode := http.StatusUnsupportedMediaType, "UNSUPPORTED"
		if id == "storage" || id == "sqlite" {
			wantStatus, wantCode = http.StatusNotFound, "NOT_FOUND"
		}
		if readErr != nil || response.StatusCode != wantStatus || !bytes.Contains(body, []byte(`"`+wantCode+`"`)) {
			t.Fatalf("mandatory storage disable was not rejected: id=%s status=%d %s err=%v", id, response.StatusCode, body, readErr)
		}
	}
	if code, raw, _ := c.request(t, "GET", "/api/v1/source-tracks", nil, ""); code != http.StatusOK {
		t.Fatalf("storage became unavailable after rejected disable: %d %s", code, raw)
	}
}
