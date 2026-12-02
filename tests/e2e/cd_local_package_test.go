package e2e_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestCDAlbumReadsLocalFilePluginDirectories(t *testing.T) {
	const allowed = "resource://archive/rips"
	const cue = "PERFORMER \"Ensemble\"\nTITLE \"Disc Archive\"\nFILE \"disc.wav\" WAVE\n TRACK 01 AUDIO\n TITLE \"Prelude\"\n INDEX 01 00:00:00\n"
	export := t.TempDir()
	album := filepath.Join(export, "rips", "Disc 1")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	wave, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"disc.wav": wave, "disc.cue": []byte(cue), "cover.png": cover.Bytes()} {
		if err := os.WriteFile(filepath.Join(album, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// 仅显式配置其他插件。抓轨设置必须可以在尚未选定目录时打开。
	cfg, base := yamlServiceConfig(t)
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.decoder.ncm", Enabled: false}}
	deployment := writeYAMLConfiguration(t, cfg)
	stop := startAudioYAMLServer(t, deployment, cfg, base)
	defer func() { stop() }()
	c := login(t, base, cfg.AccessToken)
	call := func(method, path string, body any, key string, status int, result any) []byte {
		t.Helper()
		return cdRequest(t, c, method, path, body, key, status, result)
	}
	item := pluginDisplaySnapshot(t, c)[cdalbum.PluginID]
	if !item.ConfiguredEnabled || len(item.Instances) != 1 {
		t.Fatalf("CD plugin is unavailable in the directory settings: %+v", item)
	}
	instance := item.Instances[0].InstanceID
	admin := "/api/v1/admin/plugin-instances/" + instance
	root := pluginproto.DirectoryRoot{ID: "archive", Path: export}
	output := pluginproto.DirectoryRoot{ID: "output", Path: t.TempDir()}
	save := func(read, write []pluginproto.DirectoryRoot) {
		t.Helper()
		page := readPluginSettings(t, c, local.PluginID)
		call("PUT", "/api/v1/plugin-settings/"+local.PluginID, settings.Request{ExpectedRevision: &page.Revision,
			SchemaRevision: page.Schema.Revision, Values: settings.Values{"readRoots": read, "writeRoots": write}}, "", 200, nil)
	}
	save([]pluginproto.DirectoryRoot{root}, []pluginproto.DirectoryRoot{output})
	var page plugincontrol.Directories
	call("GET", admin+"/directories", nil, "", 200, &page)
	if len(page.Items) != 1 || page.Items[0].Path != "resource://archive" || !page.Items[0].Available {
		t.Fatalf("unexpected readable CD roots: %+v", page.Items)
	}
	call("GET", admin+"/directories?path="+url.QueryEscape("resource://output"), nil, "", 403, nil)
	call("GET", admin+"/directories?path="+url.QueryEscape(export), nil, "", 403, nil)
	call("GET", admin+"/directories?path="+url.QueryEscape(page.Items[0].Path), nil, "", 200, &page)
	if len(page.Items) != 1 || page.Items[0].Path != allowed {
		t.Fatalf("cannot select rips directory: %+v", page.Items)
	}
	selected := []config.MusicRoot{{ID: "disc-root", Name: "Disc Archive", Path: allowed}}
	op := libraryManagementChange(t, c, admin+"/configuration", map[string]any{"musicRoots": selected})
	waitLibraryOperation(t, c, op.ID)
	const draftAPI = "/api/v1/cd-album-draft"
	var sources struct{ Items []workpackages.Source }
	call("GET", draftAPI+"/package-sources", nil, "", 200, &sources)
	if len(sources.Items) != 1 || sources.Items[0].ProviderID != instance || len(sources.Items[0].Roots) != 1 || sources.Items[0].Roots[0].ID != "disc-root" {
		t.Fatalf("unexpected CD sources: %+v", sources.Items)
	}
	var dirs library.PackageDirectories
	call("GET", draftAPI+"/package-directories?providerInstanceId="+instance+"&rootId=disc-root&path=.", nil, "", 200, &dirs)
	if len(dirs.Directories) != 1 || dirs.Directories[0].Path != "Disc 1" {
		t.Fatalf("unexpected CD directories: %+v", dirs)
	}
	input := workpackages.Selection{ProviderID: instance, RootID: "disc-root", Path: "Disc 1", Kind: "cd_dump"}
	wrong := input
	wrong.Path = "../other"
	call("POST", draftAPI+"/inspect", wrong, "", 400, nil)
	var draft workpackages.CDAlbumDraft
	call("POST", draftAPI+"/inspect", input, "", 200, &draft)
	if draft.Title != "Disc Archive" || draft.Description != "01. Prelude" || len(draft.Credits) != 1 || draft.Credits[0].Name != "Ensemble" || !strings.HasPrefix(draft.CoverImage, "data:image/jpeg;base64,") {
		t.Fatalf("local CUE or cover missing: title=%q, tracks=%q, credits=%v, cover bytes=%d", draft.Title, draft.Description, draft.Credits, len(draft.CoverImage))
	}
	var work works.Work
	call("POST", "/api/v1/works", works.CreateRequest{ContentType: "cd_album", Title: draft.Title, Description: draft.Description, Credits: draft.Credits, CoverImage: draft.CoverImage, ExternalIDs: []works.ExternalID{}, Tags: []string{}}, "local-cd-create", 201, &work)
	workPath := "/api/v1/works/" + work.ID
	var preview workpackages.Preview
	call("POST", workPath+"/package-previews", input, "", 200, &preview)
	if preview.Counts.Audio != 1 || preview.Counts.Attachments != 2 {
		t.Fatalf("unexpected CD preview: %+v", preview.Counts)
	}
	var imported workpackages.Package
	call("POST", workPath+"/packages", map[string]string{"previewId": preview.ID}, "local-cd-import", 200, &imported)
	var queued struct{ JobID string }
	call("POST", "/api/v1/provider-instances/"+instance+"/scan-jobs", providerScanRequest(t, c, instance), "local-cd-rescan", 202, &queued)
	if job := waitScanOptions(t, c, queued.JobID); job.Progress.Observed != 1 {
		t.Fatalf("ordinary CD rescan observed %d tracks", job.Progress.Observed)
	}
	var packages struct{ Items []workpackages.Package }
	call("GET", workPath+"/packages", nil, "", 200, &packages)
	if len(packages.Items) != 1 || packages.Items[0].ID != imported.ID || packages.Items[0].Kind != "cd_dump" {
		t.Fatalf("missing imported package %q: %+v", imported.ID, packages.Items)
	}
	var audioID, cueURL string
	for _, node := range packages.Items[0].Nodes {
		switch node.Path {
		case "disc.wav":
			if node.Track == nil || node.Track.ID != node.SourceTrackID {
				t.Fatalf("imported disc has no playable track: %+v", node)
			}
			audioID = node.SourceTrackID
		case "disc.cue":
			cueURL = workPath + "/packages/" + imported.ID + "/attachments/" + node.ID + "?download=1"
		}
	}
	if audioID == "" || cueURL == "" {
		t.Fatalf("missing audio or CUE in CD package %q", imported.ID)
	}
	if raw := call("GET", cueURL, nil, "", 200, nil); !bytes.Equal(raw, []byte(cue)) {
		t.Fatal("downloaded CUE differs from the local file")
	}
	var session playback.Description
	play := playback.CreateRequest{SourceTrackID: audioID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}}}}
	call("POST", "/api/v1/playback/sessions", play, "local-cd-play", 201, &session)
	if raw := call("GET", session.StreamURL, nil, "", 200, nil); !bytes.Equal(raw, wave) {
		t.Fatal("playback returned different bytes from the local disc")
	}
	// 已选目录与已导入记录不能保留撤销前的访问权限。
	save([]pluginproto.DirectoryRoot{}, []pluginproto.DirectoryRoot{root})
	call("GET", admin+"/directories", nil, "", 200, &page)
	if len(page.Items) != 0 {
		t.Fatalf("write-only root remained visible: %+v", page.Items)
	}
	for _, path := range []string{draftAPI + "/package-sources", workPath + "/package-sources"} {
		call("GET", path, nil, "", 200, &sources)
		if len(sources.Items) != 0 {
			t.Fatalf("revoked CD source still available at %s: %+v", path, sources.Items)
		}
	}
	call("GET", admin+"/directories?path="+url.QueryEscape(allowed), nil, "", 403, nil)
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{"GET", draftAPI + "/package-directories?providerInstanceId=" + instance + "&rootId=disc-root&path=.", nil},
		{"POST", draftAPI + "/inspect", input},
		{"GET", cueURL, nil},
		{"GET", session.StreamURL, nil},
	} {
		code, raw, _ := c.request(t, req.method, req.path, req.body, "cd-revoked")
		if code < 400 || code >= 500 {
			t.Errorf("revoked CD grant: %s %s returned %d: %.256q", req.method, req.path, code, raw)
		}
	}
	call("DELETE", "/api/v1/playback/sessions/"+session.SessionID, nil, "", 204, nil)
	save([]pluginproto.DirectoryRoot{root}, []pluginproto.DirectoryRoot{})
	stop()
	stop = startAudioYAMLServer(t, deployment, cfg, base)
	c = login(t, base, cfg.AccessToken)
	call("POST", draftAPI+"/inspect", input, "", 200, &draft)
	if err := os.WriteFile(filepath.Join(album, "disc.cue"), []byte(strings.Replace(cue, "Prelude", "Changed", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if raw := call("GET", cueURL, nil, "", 409, nil); !bytes.Contains(raw, []byte("RESOURCE_CHANGED")) {
		t.Fatalf("unrecognized attachment version conflict: %s", raw)
	}
	// 配置中仍有已选抓轨根时，服务重启后的插件开关也必须生效。
	for _, disabled := range []string{local.PluginID, cdalbum.PluginID} {
		stop()
		next := cfg
		next.Plugins = append(next.Plugins, config.Plugin{PluginID: cdalbum.PluginID, Enabled: disabled != cdalbum.PluginID,
			Instances: []config.Instance{{InstanceID: instance, Enabled: true, Config: config.InstanceConfig{MusicRoots: selected}}}})
		if disabled == local.PluginID {
			next.DisabledResourcePlugins = []string{local.PluginID}
		}
		stop = startAudioYAMLServer(t, writeYAMLConfiguration(t, next), next, base)
		c = login(t, base, cfg.AccessToken)
		call("GET", draftAPI+"/package-sources", nil, "", 200, &sources)
		if len(sources.Items) != 0 {
			t.Fatalf("disabled plugin %s still provides CD roots: %+v", disabled, sources.Items)
		}
		raw := call("POST", draftAPI+"/inspect", input, "", 503, nil)
		if !bytes.Contains(raw, []byte(`"code":"PLUGIN_DISABLED"`)) {
			t.Fatalf("unexpected CD error with %s disabled: %.256s", disabled, raw)
		}
	}
}

func cdRequest(t *testing.T, c *client, method, path string, body any, key string, status int, result any) []byte {
	t.Helper()
	code, raw, _ := c.request(t, method, path, body, key)
	if code != status {
		t.Fatalf("%s %s returned %d, want %d: %.1024s", method, path, code, status, raw)
	}
	if result != nil {
		if err := json.Unmarshal(raw, result); err != nil {
			t.Fatal(err)
		}
	}
	return raw
}
