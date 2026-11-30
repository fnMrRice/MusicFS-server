package playback_test

import (
	"bytes"
	"os"
	"testing"

	audioffmpeg "github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
	"github.com/fnMrRice/MusicFS-server/src/plugins/dspsettings"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestClientDSPBypassesStoredEffectsAndGainWithoutServerProcessor(t *testing.T) {
	old, repo, request, _ := playbackService(t)
	old.Close()
	options := dspsettings.Options{Chain: []audio.NodeSpec{{Name: "reverb", Version: 1}}, OutputLayout: "7.1", BufferFrames: 64}
	if _, err := repo.PutPluginSettings(t.Context(), "__musicfs_system__", "musicfs.dsp.global", 0, settings.Values{"schemaRevision": "dsp-settings-v1", "settings": options}); err != nil {
		t.Fatal(err)
	}
	player, err := playback.New(t.Context(), repo.Store, repo.library, nil, playback.Config{CacheRoot: t.TempDir(), MaxSessions: 8, MaxCacheBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	request.Preferences = playback.Preferences{DSPExecution: "client", GainDB: 0}
	description, err := player.Create(t.Context(), request, "client-dsp-original")
	if err != nil || description.DSPExecution != "client" || description.DeliveryMode != "proxy" || len(description.EffectiveProcessing) != 0 {
		t.Fatalf("client DSP unexpectedly required server effects: %+v %v", description, err)
	}
	request.Preferences.ForceProcessing = true
	_, err = player.Create(t.Context(), request, "client-dsp-force-conversion")
	recoveryError(t, err, "UNSUPPORTED")
}

func TestClientDSPActualAudioCacheSeekAndRecoveryStayWithoutEffects(t *testing.T) {
	ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("set MUSICFS_FFMPEG and MUSICFS_FFPROBE for client DSP isolation validation")
	}
	processor, err := audioffmpeg.NewProcessor(t.Context(), audioffmpeg.Config{Builtin: true, FFmpegPath: ffmpeg, FFprobePath: ffprobe, MaxConcurrent: 1,
		DSPChain: []audio.NodeSpec{{Name: "gain", Version: 1, Params: map[string]float64{"gainDB": -12}}}})
	if err != nil {
		t.Fatal(err)
	}
	f := recoverySetup(t, processor, 0)
	options := dspsettings.Options{Chain: []audio.NodeSpec{{Name: "gain", Version: 1, Params: map[string]float64{"gainDB": -24}}}, OutputLayout: "stereo", BufferFrames: 4096}
	if _, err := f.repo.PutPluginSettings(t.Context(), "__musicfs_system__", "musicfs.dsp.global", 0, settings.Values{"schemaRevision": "dsp-settings-v1", "settings": options}); err != nil {
		t.Fatal(err)
	}
	server := f.create(t, "default-effects-audio")
	serverAudio, err := processedBytes(t, f, server)
	if err != nil {
		t.Fatal(err)
	}
	f.request.Preferences.DSPExecution = "client"
	client := f.create(t, "client-effects-audio")
	assertClientProcessing(t, client)
	clientAudio, err := processedBytes(t, f, client)
	if err != nil {
		t.Fatal(err)
	}
	cache, err := f.repo.ListProcessedCache(t.Context())
	if err != nil || len(cache) != 1 || !bytes.Equal(clientAudio, serverAudio) {
		t.Fatalf("identical client-only representations did not reuse the cache: %+v %v", cache, err)
	}
	clientAgain := f.create(t, "client-effects-ignored-gain")
	again, err := processedBytes(t, f, clientAgain)
	if err != nil || !bytes.Equal(clientAudio, again) {
		t.Fatalf("ignored client gain changed processed audio: %v", err)
	}
	for _, operation := range []string{"seek", "recover"} {
		client, err = f.player.Control(t.Context(), client.SessionID, operation, playback.ControlRequest{AttemptID: client.AttemptID, PositionMs: 1000,
			ObservedError: &playback.ObservedError{Code: "NETWORK", Message: "Synthetic interruption"}}, "client-effects-"+operation)
		if err != nil {
			t.Fatal(err)
		}
		assertClientProcessing(t, client)
		if _, err := processedBytes(t, f, client); err != nil {
			t.Fatal(err)
		}
	}
	// 人工证据绑定无效果的处理身份；恢复仍沿用创建时的客户端执行归属。
	profile, err := f.player.CurrentRecoveryProfile(t.Context(), "client")
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := f.player.AddTimeline(t.Context(), timeline.Request{RecordingID: f.recording,
		From: timelineTarget(f.tracks[0]), To: timelineTarget(f.tracks[1]), Range: timeline.Range{EndMs: 6000}, OffsetMs: 1000, Profile: profile}, "client-audio-alignment")
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := f.player.RecoverSource(t.Context(), client.SessionID, recoveryRequest(client, f.tracks[1].ID, &evidence), "client-effects-cross-source")
	if err != nil || recovered.Decision != "continue" || recovered.Playback == nil {
		t.Fatalf("client recovery failed: %+v %v", recovered, err)
	}
	assertClientProcessing(t, *recovered.Playback)
	if _, err := processedBytes(t, f, *recovered.Playback); err != nil {
		t.Fatal(err)
	}
}

func assertClientProcessing(t *testing.T, description playback.Description) {
	t.Helper()
	if description.DSPExecution != "client" || len(description.EffectiveProcessing) != 0 {
		t.Fatalf("client session regained server effects: %+v", description)
	}
}
