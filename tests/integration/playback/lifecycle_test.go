package playback_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

type gatedRepository struct {
	*sqlite.Store
	gate    atomic.Bool
	entered chan struct{}
	proceed chan struct{}
	library *library.Service
}

func (r *gatedRepository) FindTrack(ctx context.Context, user, id string) (library.Track, error) {
	if r.gate.Load() {
		close(r.entered)
		select {
		case <-r.proceed:
		case <-ctx.Done():
			return library.Track{}, ctx.Err()
		}
	}
	return r.Store.FindTrack(ctx, user, id)
}

func playbackService(t *testing.T) (*playback.Service, *gatedRepository, playback.CreateRequest, string) {
	t.Helper()
	return playbackServiceInstance(t, "root")
}

func playbackServiceInstance(t *testing.T, instanceID string) (*playback.Service, *gatedRepository, playback.CreateRequest, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "music")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "track.wav")
	if err := os.WriteFile(path, wave, 0600); err != nil {
		t.Fatal(err)
	}
	access, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: "root", Path: root}})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := access.Inspect("root", "track.wav")
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(dir, "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if _, _, err := store.Enqueue(ctx, "admin", instanceID, testkit.ScanPlan("root"), "fixture-scan"); err != nil {
		t.Fatal(err)
	}
	job, err := store.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	observation := library.Observation{Observation: pluginproto.Observation{ExternalID: "track", RootID: "root", RelativePath: "track.wav", ObservedVersion: entry.ObservedVersion, DisplayName: "track.wav", MIME: entry.MIME, DurationMs: entry.DurationMs, SizeBytes: entry.SizeBytes}, Artists: []string{}}
	if err := store.Publish(ctx, job, testkit.ScanPublication(job, []library.Observation{observation})); err != nil {
		t.Fatal(err)
	}
	if err := store.Finish(ctx, job, 1, nil); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListTracks(ctx, "admin", instanceID, "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatal("fixture not published", err)
	}
	repo := &gatedRepository{Store: store, entered: make(chan struct{}), proceed: make(chan struct{})}
	lib := library.New(repo, jobs.New(store), []library.Runtime{{ID: instanceID, Name: "Fixture", Owner: "admin", Worker: &pluginhost.Worker{Access: access, Manifest: pluginproto.Manifest{SourceType: pluginproto.SourceLocal}}}}, nil)
	repo.library = lib
	service, err := playback.New(ctx, store, lib, &audioffmpeg.Processor{Capabilities: syntheticAudioCapabilities("")}, playback.Config{CacheRoot: filepath.Join(dir, "cache"), MaxSessions: 8, MaxCacheBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	request := playback.CreateRequest{SourceTrackID: page.Items[0].ID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}, {MIME: "audio/mpeg", CanPlay: "probably"}}}}
	return service, repo, request, path
}

func TestOriginalPlaybackChecksFormatOwnershipAndImmutableBytes(t *testing.T) {
	service, _, request, path := playbackService(t)
	d, err := service.Create(context.Background(), request, "create-once")
	if err != nil {
		t.Fatal(err)
	}
	if d.OutputProfile.Transport != "htmlAudio" {
		t.Fatalf("unexpected browser transport: %s", d.OutputProfile.Transport)
	}
	if d.OutputProfile.Codec == nil || *d.OutputProfile.Codec != "pcm_s16le" || d.SeekableRange == nil || d.SeekableRange.EndMs != 6000 {
		t.Fatal("WAV format was not validated without FFprobe")
	}
	if d.OutputProfile.Channels != 2 || d.OutputProfile.SampleRate != 48000 || d.OutputProfile.Layout != "stereo" || d.OutputProfile.BitrateBps != 1536000 {
		t.Fatalf("WAV playback lost verified output metadata: %+v", d.OutputProfile)
	}
	retry, err := service.Create(context.Background(), request, "create-once")
	if err != nil || retry.AttemptID != d.AttemptID {
		t.Fatal("create retry generated another attempt", err)
	}
	original, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	stream, err := service.OpenStream(context.Background(), d.SessionID, d.AttemptID, false)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(stream.File)
	if err != nil || !bytes.Equal(actual, original) {
		t.Fatal("cached attempt changed with the original file", err)
	}
	if err := service.Stop(context.Background(), d.SessionID); err != nil {
		t.Fatal(err)
	}
	if stream.Context.Err() == nil {
		t.Fatal("stop did not cancel an active stream")
	}
	stream.Close()
	if err := service.Stop(context.Background(), d.SessionID); err != nil {
		t.Fatal("repeated stop is not idempotent", err)
	}
}

func TestProcessedHEADAndOldAttemptDoNotBlockNewAttempt(t *testing.T) {
	service, _, request, _ := playbackService(t)
	request.Preferences.ForceProcessing = true
	d, err := service.Create(context.Background(), request, "processed-create")
	if err != nil {
		t.Fatal(err)
	}
	head, err := service.OpenStream(context.Background(), d.SessionID, d.AttemptID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer head.Close()
	old, err := service.OpenStream(context.Background(), d.SessionID, d.AttemptID, false)
	if err != nil {
		t.Fatal("HEAD prevented the real audio request", err)
	}
	defer old.Close()
	control := playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: 2000}
	next, err := service.Control(context.Background(), d.SessionID, "seek", control, "seek-once")
	if err != nil {
		t.Fatal(err)
	}
	if old.Context.Err() == nil {
		t.Fatal("old attempt was not cancelled")
	}
	current, err := service.OpenStream(context.Background(), d.SessionID, next.AttemptID, false)
	if err != nil {
		t.Fatal("old attempt cleanup blocked the new attempt", err)
	}
	defer current.Close()
	retry, err := service.Control(context.Background(), d.SessionID, "seek", control, "seek-once")
	if err != nil || retry.AttemptID != next.AttemptID {
		t.Fatal("idempotent seek was checked as a stale attempt", err)
	}
	control.PositionMs = 3000
	if _, err := service.Control(context.Background(), d.SessionID, "seek", control, "seek-once"); err == nil {
		t.Fatal("same key with changed parameters was accepted")
	}
}

func TestPendingCreateDoesNotBlockStopAndCanBeCanceled(t *testing.T) {
	service, repo, request, _ := playbackService(t)
	d, err := service.Create(context.Background(), request, "initial-create")
	if err != nil {
		t.Fatal(err)
	}
	repo.gate.Store(true)
	created := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _, err := service.Create(ctx, request, "pending-create"); created <- err }()
	<-repo.entered
	stopped := make(chan error, 1)
	go func() { stopped <- service.Stop(context.Background(), d.SessionID) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(repo.proceed)
		t.Fatal("pending create blocked unrelated stop")
	}
	cancel()
	select {
	case err := <-created:
		if err == nil {
			t.Fatal("canceled request published playback")
		}
	case <-time.After(time.Second):
		close(repo.proceed)
		t.Fatal("cancellation did not stop pending create")
	}
}
