package playback_test

import (
	"context"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/src/playback"
)

func TestOriginalAudioRequiresNoEffectsProcessor(t *testing.T) {
	for _, paused := range []bool{false, true} {
		name := "unavailable"
		if paused {
			name = "paused"
		}
		t.Run(name, func(t *testing.T) {
			old, repo, request, _ := playbackService(t)
			old.Close()
			var processor *audioffmpeg.Processor
			if paused {
				processor = &audioffmpeg.Processor{}
			}
			player, err := playback.New(context.Background(), repo.Store, repo.library, processor, playback.Config{
				CacheRoot: t.TempDir(), MaxSessions: 8, MaxCacheBytes: 16 << 20,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer player.Close()
			if paused {
				player.UpdateAudio(nil, nil)
			}
			description, err := player.Create(context.Background(), request, "required-dsp-create")
			if err != nil || description.DeliveryMode != "proxy" || description.DSPExecution != "client" {
				t.Fatal(description, err)
			}
		})
	}
}
