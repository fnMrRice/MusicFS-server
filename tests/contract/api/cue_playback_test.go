package api_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestCueContinuationContract(t *testing.T) {
	samples := testkit.ReadJSON(t, "tests/testdata/contracts/api/samples.json").([]any)
	for _, name := range []string{"create-playback", "playback"} {
		t.Run(name, func(t *testing.T) {
			for _, item := range samples {
				sample := item.(map[string]any)
				if sample["name"] != name {
					continue
				}
				schema := testkit.ContractSchema(t, "http", sample["schema"].(string))
				value := sample["value"].(map[string]any)
				check := func(label string, valid bool) {
					t.Helper()
					if err := schema.Validate(value); (err == nil) != valid {
						t.Fatalf("%s: expected valid=%v, got %v", label, valid, err)
					}
				}
				if name == "playback" {
					value["deliveryMode"], value["seekMode"] = "processed", "timeRestart"
				}
				last := map[string]any{"startFrames": 75}
				valid := []any{last}
				value["cueNext"] = valid
				check("missing first track", false)
				value["cue"] = map[string]any{"startFrames": 0}
				check("unbounded first track", false)
				value["cue"] = map[string]any{"startFrames": 0, "endFrames": 75}
				check("continuous playback", true)
				tooMany := make([]any, 999)
				for i := range tooMany {
					tooMany[i] = last
				}
				for _, invalid := range []any{nil, []any{}, []any{nil}, []any{map[string]any{"startFrames": 75, "sourceTrackId": "other"}}, tooMany} {
					value["cueNext"] = invalid
					check("invalid continuation", false)
				}
				value["cueNext"] = valid
				if name == "playback" {
					value["deliveryMode"] = "proxy"
					check("untrimmed playback", false)
					value["deliveryMode"], value["seekMode"] = "processed", "byteRange"
					check("byte seek", false)
					value["seekMode"], value["seekableRange"] = "timeRestart", nil
					check("missing range", false)
				}
				return
			}
			t.Fatal("missing playback contract sample")
		})
	}
}
