package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/playback"
)

func TestYAMLChannelPluginDisabledByDefault(t *testing.T) {
	ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("set MUSICFS_FFMPEG and MUSICFS_FFPROBE for disabled channel plugin startup validation")
	}
	music := t.TempDir()
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(music, "source.wav"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{{ID: "local", Protocol: "file", Root: music}}
	cfg.Plugins = []config.Plugin{
		{PluginID: "musicfs.plugin.source.localfiles", Execution: "builtin", Enabled: true, Instances: []config.Instance{{InstanceID: "b1548e96-3081-5c9c-8376-bf290e369d51", Enabled: true, Config: config.InstanceConfig{MusicRoots: []config.MusicRoot{{ID: "local", Name: "Music", Path: "resource://local"}}}}}},
		{PluginID: "musicfs.plugin.decoder.ffmpeg", Execution: "builtin", Enabled: true, Instances: []config.Instance{{InstanceID: "16b003e5-1bab-52bb-be10-0e83ec1c40ea", Enabled: true, Config: config.InstanceConfig{FFmpegPath: ffmpeg, FFprobePath: ffprobe}}}},
	}
	disableLocalLyricsImport(&cfg)
	startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	c := login(t, base, cfg.AccessToken)
	track := scanNCM(t, c)["source.wav"]
	for _, execution := range []string{"", "client", "server"} {
		request := playback.CreateRequest{SourceTrackID: track.ID, Preferences: playback.Preferences{DSPExecution: execution},
			Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}, {MIME: "audio/mpeg", CanPlay: "probably"}}}}
		for _, processed := range []bool{false, true} {
			request.Preferences.ForceProcessing = processed
			key, mode := execution+"-channel-original", "proxy"
			if processed {
				key, mode = execution+"-channel-transcode", "processed"
			}
			code, raw, _ := c.request(t, "POST", "/api/v1/playback/sessions", request, key)
			if execution == "server" {
				if code != 400 {
					t.Fatalf("server DSP accepted: HTTP %d", code)
				}
				continue
			}
			var description playback.Description
			if code != 201 || json.Unmarshal(raw, &description) != nil || description.DeliveryMode != mode || description.DSPExecution != "client" || description.OutputProfile.Channels != 2 || len(description.EffectiveProcessing) != 0 {
				t.Fatalf("disabled plugin changed playback: status=%d body=%s", code, raw)
			}
			code, raw, _ = c.request(t, "GET", description.StreamURL, nil, "")
			if code != 200 || len(raw) < 1000 {
				t.Fatalf("disabled plugin blocked stream: status=%d bytes=%d", code, len(raw))
			}
		}
	}
}
