package e2e_test

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/plugins/source/directoryconfig"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestLocalMusicRequiresLocalFileReaderGrant(t *testing.T) {
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	const admin = "/api/v1/admin/plugin-instances/" + instance
	const selected = "local://music/albums"
	wav, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	music, decoy := t.TempDir(), t.TempDir()
	for dir, file := range map[string]string{music: "allowed.wav", decoy: "outside.wav"} {
		if err := os.Mkdir(filepath.Join(dir, "albums"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "albums", file), wav, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{{ID: "music", Protocol: "file", Root: decoy}}
	roots := []config.MusicRoot{{ID: "collection", Name: "Collection", Path: selected}}
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{
		InstanceID: instance, Enabled: true, Config: config.InstanceConfig{MusicRoots: roots},
	}}}}
	disableLocalLyricsImport(&cfg)
	deployment := writeYAMLConfiguration(t, cfg)
	stop := startAudioYAMLServer(t, deployment, cfg, base)
	defer func() { stop() }()
	c := login(t, base, cfg.AccessToken)
	var dirs plugincontrol.Directories
	readDirectories := func(path string, status int) {
		t.Helper()
		endpoint := admin + "/directories"
		if path != "" {
			endpoint += "?path=" + url.QueryEscape(path)
		}
		expectResponse(t, c, "GET", endpoint, nil, "", status, &dirs)
	}
	expectHidden := func() {
		t.Helper()
		readDirectories("", 200)
		if len(dirs.Items) != 0 {
			t.Fatalf("directory picker exposed ungranted local folders: %+v", dirs.Items)
		}
		readDirectories(selected, 403)
		readDirectories("resource://music", 403)
	}
	save := func(read, write []pluginproto.DirectoryRoot) {
		t.Helper()
		page := readPluginSettings(t, c, local.PluginID)
		expectResponse(t, c, "PUT", "/api/v1/plugin-settings/"+local.PluginID, settings.Request{ExpectedRevision: &page.Revision,
			SchemaRevision: page.Schema.Revision, Values: settings.Values{"readRoots": read, "writeRoots": write}}, "", 200, nil)
	}
	expectHidden()
	scan := library.ScanInput{Mode: "full", SchemaRevision: directoryconfig.Configuration().SchemaRevision, RootIDs: []string{"collection"}}
	const scanPath = "/api/v1/provider-instances/" + instance + "/scan-jobs"
	expectResponse(t, c, "POST", scanPath, scan, "ungranted-music-scan", 503, nil)
	root := pluginproto.DirectoryRoot{ID: "music", Path: music}
	save([]pluginproto.DirectoryRoot{root}, []pluginproto.DirectoryRoot{})
	readDirectories("", 200)
	if len(dirs.Items) != 1 || dirs.Items[0].Path != "local://music" || !dirs.Items[0].Available {
		t.Fatalf("unexpected authorized local music directories: %+v", dirs.Items)
	}
	readDirectories("local://music", 200)
	if len(dirs.Items) != 1 || dirs.Items[0].Path != selected {
		t.Fatalf("unexpected local music subdirectories: %+v", dirs.Items)
	}
	readDirectories("resource://music", 403)
	op := libraryManagementChange(t, c, admin+"/configuration", map[string]any{"musicRoots": roots})
	waitLibraryOperation(t, c, op.ID)
	tracks := scanProvider(t, c, instance, "authorized-music-scan")
	track, ok := tracks["allowed.wav"]
	if !ok || len(tracks) != 1 {
		t.Fatalf("scan did not exclusively use the local reader's root: %+v", tracks)
	}
	var work works.Work
	expectResponse(t, c, "POST", "/api/v1/works", works.CreateRequest{ContentType: "asmr", Title: "Local recording",
		ExternalIDs: []works.ExternalID{}, Credits: []works.Credit{}, Tags: []string{}}, "local-recording", 201, &work)
	packageSources := func() []workpackages.Source {
		t.Helper()
		var page struct{ Items []workpackages.Source }
		expectResponse(t, c, "GET", "/api/v1/works/"+work.ID+"/package-sources", nil, "", 200, &page)
		return page.Items
	}
	if sources := packageSources(); len(sources) != 1 || sources[0].ProviderID != instance || len(sources[0].Roots) != 1 || sources[0].Roots[0].ID != "collection" {
		t.Fatalf("recording import did not advertise the authorized collection: %+v", sources)
	}
	play := playback.CreateRequest{SourceTrackID: track.ID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}}}}
	var session playback.Description
	expectResponse(t, c, "POST", "/api/v1/playback/sessions", play, "authorized-music-play", 201, &session)
	if raw := expectResponse(t, c, "GET", session.StreamURL, nil, "", 200, nil); !bytes.Equal(raw, wav) {
		t.Fatal("playback bytes differ from the authorized file")
	}
	// 撤销读取并保留写权限。现有索引和已缓存的播放会话仍应受读取器控制。
	save([]pluginproto.DirectoryRoot{}, []pluginproto.DirectoryRoot{root})
	expectHidden()
	if sources := packageSources(); len(sources) != 0 {
		t.Fatalf("recording import still offered revoked sources: %+v", sources)
	}
	if ids := providerScanRequest(t, c, instance)["rootIds"].([]string); len(ids) != 0 {
		t.Fatalf("scan still offered revoked directories: %v", ids)
	}
	expectResponse(t, c, "POST", scanPath, scan, "revoked-music-scan", 403, nil)
	expectResponse(t, c, "GET", session.StreamURL, nil, "", 403, nil)
	stop()
	stop = startAudioYAMLServer(t, deployment, cfg, base)
	c = login(t, base, cfg.AccessToken)
	expectHidden()
	expectResponse(t, c, "POST", scanPath, scan, "restart-music-scan", 503, nil)
	code, raw, _ := c.request(t, "POST", "/api/v1/playback/sessions", play, "restart-music-play")
	if code != 403 && code != 503 {
		t.Fatalf("indexed local music remained playable after restart: %d %.256q", code, raw)
	}
}
