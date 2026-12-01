package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/playback"
)

func TestOriginalAudioSurvivesRestartWithClientEffects(t *testing.T) {
	ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("set MUSICFS_FFMPEG and MUSICFS_FFPROBE for YAML surround validation")
	}
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "lossless.flac"))
	if err != nil {
		t.Fatal(err)
	}
	music := t.TempDir()
	source := filepath.Join(music, "surround.flac")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{{ID: "local", Protocol: "file", Root: music}}
	cfg.Plugins = []config.Plugin{
		{PluginID: "musicfs.plugin.source.localfiles", Execution: "builtin", Enabled: true, Instances: []config.Instance{{InstanceID: "b1548e96-3081-5c9c-8376-bf290e369d51", Enabled: true, Config: config.InstanceConfig{MusicRoots: []config.MusicRoot{{ID: "local", Name: "Music", Path: "resource://local"}}}}}},
		{PluginID: "musicfs.plugin.decoder.ffmpeg", Execution: "builtin", Enabled: true, Instances: []config.Instance{{InstanceID: "16b003e5-1bab-52bb-be10-0e83ec1c40ea", Enabled: true, Config: config.InstanceConfig{FFmpegPath: ffmpeg, FFprobePath: ffprobe}}}},
	}
	disableLocalLyricsImport(&cfg)
	path := writeYAMLConfiguration(t, cfg)
	originalYAML, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stop := startAudioYAMLServer(t, path, cfg, base)
	c := login(t, base, cfg.AccessToken)
	track := scanNCM(t, c)["surround.flac"]
	if track.ID == "" || track.DurationMs == nil || *track.DurationMs != 6000 {
		t.Fatalf("missing scanned audio source: %+v", track)
	}
	first := createOriginalPlayback(t, c, track.ID, "yaml-surround-initial")
	before := readOriginalStream(t, c, first.StreamURL)
	stop()
	startAudioYAMLServer(t, path, cfg, base)
	c = login(t, base, cfg.AccessToken)
	code, raw, _ := c.request(t, "GET", "/api/v1/source-tracks", nil, "")
	var page library.Page
	if code != 200 || json.Unmarshal(raw, &page) != nil || len(page.Items) != 1 || page.Items[0].ID != track.ID || page.Items[0].AssetID != track.AssetID {
		t.Fatalf("restart lost the surround source identity: %d %s", code, raw)
	}
	if code, _, _ := c.request(t, "GET", first.StreamURL, nil, ""); code != 404 {
		t.Fatalf("old surround session survived restart: %d", code)
	}
	restarted := createOriginalPlayback(t, c, track.ID, "yaml-surround-restarted")
	if restarted.SessionID == first.SessionID || restarted.AssetID != first.AssetID {
		t.Fatal("restart failed to create a new session for the same source")
	}
	after := readOriginalStream(t, c, restarted.StreamURL)
	if !bytes.Equal(before, payload) || !bytes.Equal(after, payload) {
		t.Fatal("server changed the original audio bytes")
	}
	currentYAML, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(originalYAML, currentYAML) {
		t.Fatal("restart modified the YAML surround configuration")
	}
	currentSource, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(payload, currentSource) {
		t.Fatal("surround processing modified the source")
	}
}

func createOriginalPlayback(t *testing.T, c *client, trackID, key string) playback.Description {
	t.Helper()
	request := playback.CreateRequest{SourceTrackID: trackID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/flac", CanPlay: "probably"}}}}
	code, raw, _ := c.request(t, "POST", "/api/v1/playback/sessions", request, key)
	var description playback.Description
	if code != 201 || json.Unmarshal(raw, &description) != nil {
		t.Fatalf("YAML surround negotiation failed: %d %s", code, raw)
	}
	if description.DeliveryMode != "proxy" || description.DSPExecution != "client" || len(description.EffectiveProcessing) != 0 {
		t.Fatalf("unexpected processing on original audio: %+v", description)
	}
	return description
}

func readOriginalStream(t *testing.T, c *client, url string) []byte {
	t.Helper()
	code, data, _ := c.request(t, "GET", url, nil, "")
	if code != 200 {
		t.Fatalf("read original audio: HTTP %d", code)
	}
	return data
}
