package e2e_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/ftp"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/nas"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/smbfixture"
	"golang.org/x/net/webdav"
)

func TestCDPackageReadsFTPAndSMBDirectories(t *testing.T) {
	share := t.TempDir()
	disc := filepath.Join(share, "rips", "Album", "Disc 1")
	if err := os.MkdirAll(disc, 0700); err != nil {
		t.Fatal(err)
	}
	wave, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disc, "track.bin"), wave, 0600); err != nil {
		t.Fatal(err)
	}
	// 固定已发布目录的时间戳。Windows 可能在首次按路径读取目录时刷新父目录项的时间。
	stamp := time.Unix(1700000000, 0)
	for _, directory := range []string{disc, filepath.Dir(disc), filepath.Join(share, "rips")} {
		if err := os.Chtimes(directory, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, reader resource.Plugin, loc resource.Location) {
		t.Helper()
		access, err := sourceaccess.NewContext(t.Context(), []sourceaccess.RootConfig{{
			ID: "music", Subdirectory: "rips", Reader: reader, Location: loc,
		}})
		if err != nil {
			t.Fatal(err)
		}
		options := pluginproto.ImportOptions{SkipHidden: true, RespectNoMedia: true}
		dirs, err := access.PackageDirectories(t.Context(), "music", "Album", options)
		if err != nil || len(dirs.Directories) != 1 || dirs.Directories[0].Path != "Album/Disc 1" {
			t.Fatalf("unexpected CD directories: %+v, %v", dirs, err)
		}
		snapshot, err := access.PackageSnapshot(t.Context(), "music", "Album", options)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range snapshot.Entries {
			if entry.Path == "Disc 1/track.bin" && entry.Kind == "audio" && entry.SizeBytes == int64(len(wave)) && entry.Version != "" {
				return
			}
		}
		t.Fatalf("missing nested audio file in package snapshot: %+v", snapshot.Entries)
	}
	t.Run("FTP", func(t *testing.T) {
		check(t, ftp.Plugin{}, resource.Location{ID: "remote", Protocol: "ftp", Host: "127.0.0.1", Port: startTestFTP(t, share), Root: "/"})
	})
	t.Run("SMB", func(t *testing.T) {
		check(t, nas.Plugin{}, smbfixture.Start(t, share))
	})
}

func TestCDAlbumImportsGrantedWebDAVDirectory(t *testing.T) {
	const instance = "b2a29f99-13d2-5345-b074-3f41be3cd3b0"
	const allowed = "resource://remote/rips"
	const cue = "PERFORMER \"Ensemble\"\nTITLE \"Remote Album\"\nFILE \"disc.wav\" WAVE\n TRACK 01 AUDIO\n TITLE \"Prelude\"\n INDEX 01 00:00:00\n"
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
	var audioReads atomic.Int64
	files := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(export), LockSystem: webdav.NewMemLS()}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/disc.wav") {
			audioReads.Add(1)
		}
		files.ServeHTTP(w, r)
	}))
	defer dav.Close()
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{{ID: "remote", Protocol: "webdav", Root: dav.URL + "/dav/"}}
	cfg.Plugins = []config.Plugin{{PluginID: cdalbum.PluginID, Enabled: true, Instances: []config.Instance{{
		ImportDefaults: &pluginproto.ImportOverrides{ImportLyrics: new(bool)},
		InstanceID:     instance, Enabled: true,
		Permissions: &config.Permissions{ReadDirectories: []string{allowed}},
		Config:      config.InstanceConfig{MusicRoots: []config.MusicRoot{{ID: "disc-root", Name: "CD Archive", Path: allowed}}},
	}}}}
	expectedImportReads := int64(2)
	if ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE"); ffmpeg != "" && ffprobe != "" {
		cfg.Plugins = append(cfg.Plugins, config.Plugin{PluginID: "musicfs.plugin.decoder.ffmpeg", Enabled: true, Instances: []config.Instance{{
			InstanceID: "16b003e5-1bab-52bb-be10-0e83ec1c40ea", Enabled: true, Config: config.InstanceConfig{FFmpegPath: ffmpeg, FFprobePath: ffprobe},
		}}})
		expectedImportReads++
	}
	stop := startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	defer stop()
	c := login(t, base, cfg.AccessToken)
	call := func(method, path string, body any, key string, status int, result any) []byte {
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

	call("GET", "/api/v1/admin/plugin-instances/"+instance+"/directories?path="+url.QueryEscape("resource://remote"), nil, "", 403, nil)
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
	readsBeforeDraft := audioReads.Load()
	call("POST", draftAPI+"/inspect", input, "", 200, &draft)
	if n := audioReads.Load() - readsBeforeDraft; n != 0 {
		t.Fatalf("draft fetched the audio file %d times", n)
	}
	if draft.Title != "Remote Album" || draft.Description != "01. Prelude" || len(draft.Credits) != 1 || draft.Credits[0].Name != "Ensemble" || !strings.HasPrefix(draft.CoverImage, "data:image/jpeg;base64,") {
		t.Fatalf("remote CUE or cover missing: title=%q, tracks=%q, credits=%v, cover bytes=%d", draft.Title, draft.Description, draft.Credits, len(draft.CoverImage))
	}
	var work works.Work
	call("POST", "/api/v1/works", works.CreateRequest{ContentType: "cd_album", Title: draft.Title, Description: draft.Description, Credits: draft.Credits, CoverImage: draft.CoverImage, ExternalIDs: []works.ExternalID{}, Tags: []string{}}, "webdav-cd-create", 201, &work)
	workPath := "/api/v1/works/" + work.ID
	var preview workpackages.Preview
	call("POST", workPath+"/package-previews", input, "", 200, &preview)
	if preview.Counts.Audio != 1 || preview.Counts.Attachments != 2 {
		t.Fatalf("unexpected CD preview: %+v", preview.Counts)
	}
	var imported workpackages.Package
	readsBeforeImport := audioReads.Load()
	call("POST", workPath+"/packages", map[string]string{"previewId": preview.ID}, "webdav-cd-import", 200, &imported)
	if n := audioReads.Load() - readsBeforeImport; n != expectedImportReads {
		t.Fatalf("CD import fetched the track %d times, want %d", n, expectedImportReads)
	}
	var queued struct{ JobID string }
	call("POST", "/api/v1/provider-instances/"+instance+"/scan-jobs", providerScanRequest(t, c, instance), "webdav-cd-rescan", 202, &queued)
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
		t.Fatal("downloaded CUE differs from the remote file")
	}
	var session playback.Description
	play := playback.CreateRequest{SourceTrackID: audioID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}}}}
	call("POST", "/api/v1/playback/sessions", play, "webdav-cd-play", 201, &session)
	if raw := call("GET", session.StreamURL, nil, "", 200, nil); !bytes.Equal(raw, wave) {
		t.Fatal("playback returned different bytes from the remote disc")
	}
	call("DELETE", "/api/v1/playback/sessions/"+session.SessionID, nil, "", 204, nil)
	if err := os.WriteFile(filepath.Join(album, "disc.cue"), []byte(strings.Replace(cue, "Prelude", "Changed", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if raw := call("GET", cueURL, nil, "", 409, nil); !bytes.Contains(raw, []byte("RESOURCE_CHANGED")) {
		t.Fatalf("unrecognized attachment version conflict: %s", raw)
	}
}
