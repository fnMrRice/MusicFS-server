package plugins_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
)

func onlineBinary(t *testing.T, pkg, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", path, pkg)
	cmd.Dir = filepath.Join("..", "..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build online worker: %v %s", err, out)
	}
	return path
}
func onlineConfig(t *testing.T, path, platform string) pluginhost.OnlineConfig {
	t.Helper()
	if path == "" {
		return pluginhost.OnlineConfig{Transport: &testkit.OnlineTransport{}, StateDir: t.TempDir(), Platform: platform, UserID: "owner", InstanceID: "a82dbe7f-4bf7-5101-9317-70c7890b19d7", Timeout: 3 * time.Second}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	return pluginhost.OnlineConfig{Unsandboxed: testkit.OnlineFixtureApproval(t, platform, digest), ApprovedWorker: body, SHA256: digest, StateDir: t.TempDir(), Platform: platform, UserID: "owner", InstanceID: "a82dbe7f-4bf7-5101-9317-70c7890b19d7", Timeout: 3 * time.Second}
}
func onlineExpect(t *testing.T, err error, code string) {
	t.Helper()
	var failure *domain.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}
func onlineStart(t *testing.T, cfg pluginhost.OnlineConfig) *pluginhost.OnlineWorker {
	t.Helper()
	w, err := pluginhost.StartOnline(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func TestActualOnlineWorkerMappingScopeAndCleanup(t *testing.T) {
	cfg := onlineConfig(t, "", online.Netease)
	w := onlineStart(t, cfg)
	for _, capability := range w.Descriptor().Capabilities {
		if capability.Name == "recommendations.tracks" && capability.Supported {
			t.Fatal("daily recommendations were advertised as a separate feed")
		}
	}
	_, err := w.PublicRecommendations(context.Background(), 1)
	onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
	loginOnlineFixture(t, w)
	page, err := w.Search(context.Background(), online.SearchRequest{Query: "fixture", Limit: 1})
	if err != nil || len(page.Tracks) != 1 || page.Tracks[0].ExternalID != "42" {
		t.Fatalf("search: %+v %v", page, err)
	}
	time.Sleep(1010 * time.Millisecond)
	track, err := w.Metadata(context.Background(), "42")
	if err != nil || track.ExternalID != "42" {
		t.Fatalf("metadata: %+v %v", track, err)
	}
	time.Sleep(1010 * time.Millisecond)
	recs, err := w.PublicRecommendations(context.Background(), 1)
	if err != nil || len(recs.Items) != 1 || !recs.Personalized || recs.Items[0].Playlist.ExternalID != "daily-songs:12345" {
		t.Fatalf("recommendations: %+v %v", recs, err)
	}
	time.Sleep(1010 * time.Millisecond)
	daily, err := w.PlaylistTracks(context.Background(), online.PlaylistTracksRequest{ExternalID: recs.Items[0].Playlist.ExternalID, Limit: 1})
	if err != nil || len(daily.Items) != 1 || daily.Items[0].Track == nil || daily.Items[0].Track.ExternalID != "42" || daily.ObservedAt.IsZero() {
		t.Fatalf("daily playlist tracks: %+v %v", daily, err)
	}
	time.Sleep(1010 * time.Millisecond)
	playlist, err := w.ObservePlaylist(context.Background(), "91")
	if err != nil || !playlist.Complete || playlist.Consistency != online.Unversioned || len(playlist.Entries) != 3 || playlist.Entries[0].ExternalTrackID != playlist.Entries[1].ExternalTrackID || playlist.Entries[1].Position != 1 {
		t.Fatalf("playlist: %+v %v", playlist, err)
	}
	audio, err := w.DescribeAudio(context.Background(), "42")
	if err != nil || audio.Quality != "exhigh" || audio.MIME != "audio/mpeg" {
		t.Fatalf("audio description: %+v %v", audio, err)
	}
	_, accountChanged, err := w.PlatformAudioSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-accountChanged:
	case <-time.After(time.Second):
		t.Fatal("worker exit retained cached audio authorization")
	}
	select {
	case <-w.Done():
	default:
		t.Fatal("process cleanup was not completed")
	}
	entries, err := os.ReadDir(cfg.StateDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "credentials" || !entries[0].IsDir() {
		t.Fatalf("working directory was not reclaimed: %v", err)
	}
	_, err = w.Search(context.Background(), online.SearchRequest{Query: "fixture", Limit: 1})
	onlineExpect(t, err, "SOURCE_OFFLINE")
}

func TestActualOnlineWorkerCancellationAndInvalidResults(t *testing.T) {
	cfg := onlineConfig(t, "", online.Netease)
	w := onlineStart(t, cfg)
	loginOnlineFixture(t, w)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := w.Search(ctx, online.SearchRequest{Query: "slow", Limit: 1})
	if !errors.Is(err, context.DeadlineExceeded) {
		onlineExpect(t, err, "CANCELED")
	}
	if _, err = w.Describe(context.Background()); err != nil {
		t.Fatalf("cancellation broke the control channel: %v", err)
	}
	_ = w.Close()
	path := onlineBinary(t, "./tests/testkit/online-worker", "invalid-result")
	for _, mode := range []string{"bad-scope", "bad-url"} {
		fixture := onlineConfig(t, path, testkit.ResultFixturePlatform)
		fixture.Args = []string{mode}
		bad := onlineStart(t, fixture)
		_, err = bad.Search(context.Background(), online.SearchRequest{Query: "fixture", Limit: 1})
		onlineExpect(t, err, "PROTOCOL_MISMATCH")
		_ = bad.Close()
	}
}

func TestActualOnlineEntrypointsAndUnsupportedPlatforms(t *testing.T) {
	for _, platform := range []string{online.Netease, online.QQMusic, online.AppleMusic} {
		t.Run(platform, func(t *testing.T) {
			cfg := onlineConfig(t, "", platform)
			w := onlineStart(t, cfg)
			if d := w.Descriptor(); d.Platform != platform || d.Validate(platform) != nil {
				t.Fatal("descriptor mismatch")
			}
			onlineExpect(t, w.Resolve(context.Background(), "42"), "PLATFORM_AUTH_REQUIRED")
			if platform == online.AppleMusic {
				_, err := w.Search(context.Background(), online.SearchRequest{Query: "fixture", Limit: 1})
				onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
			}
			if platform == online.QQMusic {
				_, err := w.Metadata(context.Background(), "SyntheticMID")
				onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
			}
			_ = w.Close()
			cfg.Platform = "unregistered-platform"
			if wrong, err := pluginhost.StartOnline(context.Background(), cfg); err == nil {
				wrong.Close()
				t.Fatal("unregistered platform was accepted")
			}
		})
	}
}

func TestOnlineDisabledAndChecksumRejectBeforeStart(t *testing.T) {
	cfg := pluginhost.OnlineConfig{SHA256: strings.Repeat("0", 64), StateDir: filepath.Join(t.TempDir(), "must-not-exist"), Platform: online.Netease, UserID: "owner", InstanceID: "1463118e-e2d1-564a-ab70-05a357c1b9bf", Disabled: true}
	if w, err := pluginhost.StartOnline(context.Background(), cfg); err == nil {
		w.Close()
		t.Fatal("disabled instance started")
	}
	if _, err := os.Stat(cfg.StateDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("disabled instance created runtime state")
	}
	cfg = onlineConfig(t, "", online.QQMusic)
	cfg.ApprovedWorker = []byte("unapproved")
	if w, err := pluginhost.StartOnline(context.Background(), cfg); err == nil {
		w.Close()
		t.Fatal("builtin accepted external executable")
	}
	cfg.ApprovedWorker = nil
	w := onlineStart(t, cfg)
	_, err := w.Search(context.Background(), online.SearchRequest{Query: "fixture", Limit: 1})
	onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
}

func loginOnlineFixture(t *testing.T, w *pluginhost.OnlineWorker) {
	t.Helper()
	begin, err := w.PlatformAccount(context.Background(), online.AccountRequest{Action: "begin"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3100 * time.Millisecond)
	result, err := w.PlatformAccount(context.Background(), online.AccountRequest{Action: "poll", LoginID: begin.LoginID})
	if err != nil || result.State != "signedIn" {
		t.Fatal("fixture login", result.State, err)
	}
	time.Sleep(1010 * time.Millisecond)
}
