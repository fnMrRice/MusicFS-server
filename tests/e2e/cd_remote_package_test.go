package e2e_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/ftp"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/nas"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/smbfixture"
)

func TestSourceAccessReadsFTPAndSMBPackageDirectories(t *testing.T) {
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
			t.Fatalf("unexpected package directories: %+v, %v", dirs, err)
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

func TestCDDirectoryIgnoresRemoteResourceLocations(t *testing.T) {
	var requests atomic.Int32
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer dav.Close()
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{{ID: "remote", Protocol: "webdav", Root: dav.URL + "/dav/"}}
	const instance = "b2a29f99-13d2-5345-b074-3f41be3cd3b0"
	cfg.Plugins = []config.Plugin{{PluginID: cdalbum.PluginID, Enabled: true, Instances: []config.Instance{{
		InstanceID: instance, Enabled: true, Config: config.InstanceConfig{MusicRoots: []config.MusicRoot{{
			ID: "disc-root", Name: "Remote Disc Archive", Path: "resource://remote",
		}}},
	}}}}
	startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	c := login(t, base, cfg.AccessToken)
	const path = "/api/v1/admin/plugin-instances/" + instance + "/directories"
	var page plugincontrol.Directories
	expectResponse(t, c, "GET", path, nil, "", 200, &page)
	if len(page.Items) != 0 {
		t.Fatalf("unexpected CD locations: %+v", page.Items)
	}
	expectResponse(t, c, "GET", path+"?path=resource%3A%2F%2Fremote", nil, "", 403, nil)
	const draftAPI = "/api/v1/cd-album-draft"
	var sources struct{ Items []workpackages.Source }
	expectResponse(t, c, "GET", draftAPI+"/package-sources", nil, "", 200, &sources)
	if len(sources.Items) != 0 {
		t.Fatalf("CD import advertised the remote location: %+v", sources.Items)
	}
	expectResponse(t, c, "POST", draftAPI+"/inspect", workpackages.Selection{ProviderID: instance, RootID: "disc-root", Path: ".", Kind: "cd_dump"}, "", 503, nil)
	if requests.Load() != 0 {
		t.Fatal("CD directory access contacted the remote location")
	}
}
