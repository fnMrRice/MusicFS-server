package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/smbfixture"
)

func TestSMBResourceScanAndPlayback(t *testing.T) {
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	const allowed = "resource://test/music"
	share := t.TempDir()
	album := filepath.Join(share, "music", "album")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{filepath.Join(album, "first.wav"), filepath.Join(share, "outside.wav")} {
		if err := os.WriteFile(target, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = []resource.Location{smbfixture.Start(t, share)}
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{
		InstanceID: instance, Enabled: true, Permissions: &config.Permissions{ReadDirectories: []string{allowed}},
	}}}}
	disableLocalLyricsImport(&cfg)
	stop := startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	defer stop()
	c := login(t, base, cfg.AccessToken)
	prefix := "/api/v1/admin/plugin-instances/" + instance
	code, raw, _ := c.request(t, "GET", prefix+"/directories?path="+url.QueryEscape("resource://test"), nil, "")
	if code != 403 {
		t.Fatalf("unauthorized NAS root: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", prefix+"/directories?path="+url.QueryEscape(allowed), nil, "")
	if code != 200 || !bytes.Contains(raw, []byte(allowed+"/album")) {
		t.Fatalf("browse NAS: %d %s", code, raw)
	}
	change := libraryManagementChange(t, c, prefix+"/configuration", map[string]any{
		"musicRoots": []config.MusicRoot{{ID: "music", Name: "SMB", Path: allowed + "/album"}},
	})
	waitLibraryOperation(t, c, change.ID)
	tracks := scanProvider(t, c, instance, "nas-smb-scan")
	first, ok := tracks["first.wav"]
	if len(tracks) != 1 || !ok {
		t.Fatalf("unexpected SMB library: %v", tracks)
	}
	request := playback.CreateRequest{SourceTrackID: first.ID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}}}}
	code, raw, _ = c.request(t, "POST", "/api/v1/playback/sessions", request, "nas-smb-playback")
	var session playback.Description
	if code != 201 || json.Unmarshal(raw, &session) != nil || session.StreamURL == "" {
		t.Fatalf("SMB playback: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", session.StreamURL, nil, "")
	if code != 200 || !bytes.Equal(raw, payload) {
		t.Fatalf("SMB audio: status %d, got %d bytes, want %d", code, len(raw), len(payload))
	}
	if code, _, _ := c.request(t, "DELETE", "/api/v1/playback/sessions/"+session.SessionID, nil, ""); code != 204 {
		t.Fatalf("close SMB session: %d", code)
	}
}
