package plugincontrol_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

func TestServerInventoryOmitsPlaybackClientEffects(t *testing.T) {
	manager, err := plugincontrol.New(t.Context(), config.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	for _, item := range manager.Snapshot().Items {
		for _, feature := range item.Plugin.Features {
			if feature == "audio-dsp" {
				t.Fatal("playback client effect exposed by the server", item.PluginID)
			}
		}
	}
}
