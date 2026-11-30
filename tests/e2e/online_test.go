package e2e_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func onlinePlugin(platform, program string, ids ...string) config.Plugin {
	instances := []config.Instance{}
	for _, id := range ids {
		instances = append(instances, config.Instance{InstanceID: id, Enabled: true})
	}
	return config.Plugin{PluginID: "musicfs.plugin.source." + platform, Execution: "process", Executable: program, Enabled: true, Instances: instances}
}

func TestOnlineActualServerRequiresPlatformLoginAndDisabledRestart(t *testing.T) {
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	dir := t.TempDir()
	fixture := filepath.Join(dir, "netfixture"+suffix)
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", fixture, "./tests/testkit/online-worker")
	cmd.Dir = testkit.RepositoryRoot()
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build online fixture: %v %s", err, raw)
	}
	qqFixture := filepath.Join(dir, "qqfixture"+suffix)
	body, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(qqFixture, body, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	cfg.Plugins = []config.Plugin{onlinePlugin(online.Netease, fixture, "7fe223d0-a3bd-5e87-87f8-305dc26d9041", "db019d81-1fbb-528c-a9f7-9c47006844a2"), onlinePlugin(online.QQMusic, qqFixture, "b5e86bbe-524b-53fc-bde9-bbe3cbb02a80"), onlinePlugin(online.AppleMusic, build(t, "musicfs-plugin-applemusic"), "2e2b7962-89d2-5815-9804-0d395497f906")}
	cfg.Plugins[0].Instances = append(cfg.Plugins[0].Instances, config.Instance{InstanceID: "9d986e6a-04fd-522e-b5b5-eb9f28ac4ce6"})
	var resolvedID string
	t.Run("authenticated-source-scope", func(t *testing.T) {
		startNCMServer(t, cfg, base)
		c := login(t, base, cfg.AccessToken)
		instances := albumRequest[struct {
			Items []onlinehost.Instance `json:"items"`
		}](t, c, "GET", "/online-instances", nil, "", 200, "OnlineInstances")
		if len(instances.Items) != 5 {
			t.Fatal("configured online instances missing")
		}
		for _, instance := range instances.Items {
			want := "loginRequired"
			if instance.InstanceID == "9d986e6a-04fd-522e-b5b5-eb9f28ac4ce6" {
				want = "offline"
			}
			if instance.Availability != want || instance.AccountID != "" {
				t.Fatalf("incorrect runtime availability: %+v", instance)
			}
		}
		for _, id := range []string{"7fe223d0-a3bd-5e87-87f8-305dc26d9041", "db019d81-1fbb-528c-a9f7-9c47006844a2", "b5e86bbe-524b-53fc-bde9-bbe3cbb02a80", "2e2b7962-89d2-5815-9804-0d395497f906"} {
			code, raw, _ := c.request(t, "GET", "/api/v1/online-instances/"+id+"/search?q=sample", nil, "")
			if code != 403 {
				t.Fatalf("anonymous query allowed: %s %d %s", id, code, raw)
			}
		}
		code, raw, _ := c.request(t, "POST", "/api/v1/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/account", map[string]string{"action": "begin"}, "")
		var begin online.AccountView
		if code != 200 || json.Unmarshal(raw, &begin) != nil {
			t.Fatalf("begin: %d %s", code, raw)
		}
		time.Sleep(3100 * time.Millisecond)
		code, raw, _ = c.request(t, "POST", "/api/v1/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/account", map[string]string{"action": "poll", "loginId": begin.LoginID}, "")
		if code != 200 {
			t.Fatalf("poll: %d %s", code, raw)
		}
		time.Sleep(1010 * time.Millisecond)
		page := albumRequest[online.SearchPage](t, c, "GET", "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/search?q=Synthetic&limit=1", nil, "", 200, "OnlineSearchPage")
		if len(page.Tracks) != 1 || page.Tracks[0].ExternalID != "42" {
			t.Fatal("real worker metadata was not delivered")
		}
		for _, tc := range []struct {
			path   string
			status int
		}{{"7fe223d0-a3bd-5e87-87f8-305dc26d9041/search?q=Synthetic&limit=1", 429}, {"9d986e6a-04fd-522e-b5b5-eb9f28ac4ce6/search?q=Synthetic", 503}, {"2e2b7962-89d2-5815-9804-0d395497f906/search?q=Synthetic", 403}, {"b5e86bbe-524b-53fc-bde9-bbe3cbb02a80/search?q=Synthetic", 403}} {
			code, raw, _ := c.request(t, "GET", "/api/v1/online-instances/"+tc.path, nil, "")
			if code != tc.status {
				t.Fatalf("bounded platform failure %s: %d %s", tc.path, code, raw)
			}
			testkit.ValidateHTTP(t, "Error", raw)
		}
		time.Sleep(1050 * time.Millisecond)
		track := albumRequest[online.Track](t, c, "GET", "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/tracks/42", nil, "", 200, "OnlineTrack")
		if track.PlaybackAvailability != "unknown" || track.MetadataDigest == "" {
			t.Fatal("metadata was incorrectly advertised as audio")
		}
		time.Sleep(1050 * time.Millisecond)
		recommendations := albumRequest[online.RecommendationPage](t, c, "GET", "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/recommendations?limit=1", nil, "", 200, "OnlineRecommendationPage")
		if !recommendations.Personalized || recommendations.NextCursor != nil || len(recommendations.Items) != 1 || recommendations.Items[0].Playlist.ExternalID != "daily-songs:12345" {
			t.Fatal("account daily playlist missing from recommendations")
		}
		dailyPath := "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/playlists/" + recommendations.Items[0].Playlist.ExternalID + "/tracks?limit=1"
		time.Sleep(1050 * time.Millisecond)
		daily := albumRequest[online.PlaylistTracksPage](t, c, "GET", dailyPath, nil, "", 200, "OnlinePlaylistTracksPage")
		if daily.Playlist.Writable || daily.Playlist.CoverURL == nil || len(daily.Items) != 1 || daily.Items[0].Track == nil || daily.Items[0].Track.ExternalID != "42" || daily.NextCursor != nil {
			t.Fatalf("daily playlist read returned invalid metadata: %+v", daily)
		}
		time.Sleep(1050 * time.Millisecond)
		observation := albumRequest[online.PlaylistObservation](t, c, "GET", "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/playlists/91", nil, "", 200, "OnlineObservation")
		if !observation.Complete || observation.Consistency != online.Unversioned || len(observation.Entries) != 3 || observation.Entries[0].ExternalTrackID != observation.Entries[1].ExternalTrackID {
			t.Fatal("playlist occurrences or observation semantics changed")
		}
		assertOnlineDoesNotImport(t, c)
		time.Sleep(1050 * time.Millisecond)
		resolved := albumRequest[library.Track](t, c, "POST", "/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/tracks/42/resolve", struct{}{}, "", 200, "SourceTrack")
		if resolved.ID == "" || resolved.Downloaded || len(resolved.DownloadVersions) > 0 {
			t.Fatal("resolving a source should register its metadata without downloading audio")
		}
		resolvedID = resolved.ID
		for _, id := range []string{"b5e86bbe-524b-53fc-bde9-bbe3cbb02a80", "2e2b7962-89d2-5815-9804-0d395497f906"} {
			code, raw, _ := c.request(t, "POST", "/api/v1/online-instances/"+id+"/tracks/42/resolve", struct{}{}, "")
			if code != 403 {
				t.Fatalf("unauthenticated audio resolve: %d %s", code, raw)
			}
		}
		code, raw, _ = c.request(t, "POST", "/api/v1/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/account", map[string]string{"action": "logout"}, "")
		if code != 200 {
			t.Fatalf("logout: %d %s", code, raw)
		}
		code, raw, _ = c.request(t, "GET", "/api/v1"+dailyPath, nil, "")
		if code != 403 {
			t.Fatalf("signed-out account could read daily playlist: %d %s", code, raw)
		}
		code, raw, _ = c.request(t, "GET", "/api/v1/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/search?q=sample", nil, "")
		if code != 403 {
			t.Fatalf("query after logout: %d %s", code, raw)
		}
		albumRequest[library.Track](t, c, "GET", "/source-tracks/"+resolvedID, nil, "", 200, "SourceTrack")
	})
	t.Run("disabled-restart", func(t *testing.T) {
		for i := range cfg.Plugins {
			cfg.Plugins[i].Enabled = false
		}
		startNCMServer(t, cfg, base)
		c := login(t, base, cfg.AccessToken)
		code, raw, _ := c.request(t, "GET", "/api/v1/online-instances/7fe223d0-a3bd-5e87-87f8-305dc26d9041/search?q=Synthetic", nil, "")
		if code != 503 {
			t.Fatalf("disabled provider was used: %d %s", code, raw)
		}
		if resolvedID != "" {
			albumRequest[library.Track](t, c, "GET", "/source-tracks/"+resolvedID, nil, "", 200, "SourceTrack")
		}
	})
}

func assertOnlineDoesNotImport(t *testing.T, c *client) {
	t.Helper()
	code, raw, _ := c.request(t, "GET", "/api/v1/source-tracks", nil, "")
	var page struct {
		Items []json.RawMessage `json:"items"`
	}
	if code != 200 || json.Unmarshal(raw, &page) != nil || len(page.Items) != 0 {
		t.Fatalf("public observation implicitly imported sources: %d %s", code, raw)
	}
}
