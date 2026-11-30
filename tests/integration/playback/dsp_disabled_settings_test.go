package playback_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
	"github.com/fnMrRice/MusicFS-server/src/plugins/dspsettings"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestDisabledProcessorAllowsEmptyStereoDSPButPreservesProcessingRequirements(t *testing.T) {
	for _, scenario := range []string{"original", "server", "forced", "gain", "effect", "surround"} {
		t.Run(scenario, func(t *testing.T) {
			original, repo, request, _ := playbackService(t)
			original.Close()
			options := dspsettings.Options{Chain: []audio.NodeSpec{}, OutputLayout: "stereo", BufferFrames: 64}
			switch scenario {
			case "server":
				request.Preferences.DSPExecution = "server"
			case "forced":
				request.Preferences.ForceProcessing = true
			case "gain":
				request.Preferences.GainDB = -6
			case "effect":
				options.Chain = []audio.NodeSpec{{Name: "reverb", Version: 1}}
			case "surround":
				options.OutputLayout = "7.1"
			}
			if _, err := repo.PutPluginSettings(t.Context(), "__musicfs_system__", "musicfs.dsp.global", 0, settings.Values{"schemaRevision": "dsp-settings-v1", "settings": options}); err != nil {
				t.Fatal(err)
			}
			player, err := playback.New(t.Context(), repo.Store, repo.library, nil, playback.Config{CacheRoot: t.TempDir(), MaxSessions: 8, MaxCacheBytes: 16 << 20})
			if err != nil {
				t.Fatal(err)
			}
			defer player.Close()
			description, err := player.Create(t.Context(), request, "disabled-dsp-create")
			if scenario == "server" || scenario == "gain" {
				recoveryError(t, err, "INVALID_ARGUMENT")
				return
			}
			if scenario == "forced" {
				recoveryError(t, err, "UNSUPPORTED")
				return
			}
			if err != nil || description.DSPExecution != "client" || description.DeliveryMode != "proxy" || len(description.EffectiveProcessing) != 0 {
				t.Fatal("empty stereo settings blocked original audio", description, err)
			}
		})
	}
}
