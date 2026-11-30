package playback_test

import (
	"bytes"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
)

func TestLegacyEffectsDoNotChangePlaybackAudio(t *testing.T) {
	plain, cfg := cacheAudioProcessor(t)
	f := recoverySetup(t, plain, 0)
	baseline, err := processedBytes(t, f, f.create(t, "baseline-transcode"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.DSPChain = []audio.NodeSpec{{Name: "gain", Version: 1, Params: map[string]float64{"gainDB": -12}}}
	legacy, err := audioffmpeg.NewProcessor(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.player.UpdateAudio(legacy, nil)
	f.request.Preferences.ForceProcessing = false
	native := f.create(t, "legacy-original")
	if native.DeliveryMode != "proxy" {
		t.Fatal("legacy effect forced transcoding", native)
	}
	assertClientProcessing(t, native)
	f.request.Preferences.ForceProcessing = true
	d := f.create(t, "legacy-transcode")
	assertClientProcessing(t, d)
	encoded, err := processedBytes(t, f, d)
	if err != nil || !bytes.Equal(encoded, baseline) {
		t.Fatal("legacy effect changed delivered audio", err)
	}
	entries, err := f.repo.ListProcessedCache(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatal("legacy effect changed the cache identity", entries, err)
	}
}
