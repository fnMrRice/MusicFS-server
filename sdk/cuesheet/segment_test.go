package cuesheet_test

import (
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
)

func TestSegmentContract(t *testing.T) {
	for _, raw := range []string{
		`{"startFrames":0}`, `{"startFrames":1,"endFrames":2}`,
		`{"startFrames":6479999,"endFrames":6480000}`,
	} {
		var segment cuesheet.Segment
		if err := json.Unmarshal([]byte(raw), &segment); err != nil || !segment.Valid() {
			t.Fatalf("rejected %s: %v", raw, err)
		}
		clone := segment.Clone()
		data, err := json.Marshal(clone)
		if err != nil || string(data) != raw || !segment.Equal(clone) || clone.Equal(nil) {
			t.Fatalf("changed segment %s: %s (%v)", raw, data, err)
		}
		if clone.EndFrames != nil {
			*clone.EndFrames--
			if segment.Equal(clone) {
				t.Fatal("clone shares end frame with original")
			}
		}
	}
	for _, raw := range []string{
		"null", "{}", `{"startFrames":null}`, `{"startFrames":0,"endFrames":null}`,
		`{"startFrames":-1}`, `{"startFrames":0.5}`, `{"startFrames":6480000}`,
		`{"startFrames":1,"endFrames":1}`, `{"startFrames":2,"endFrames":1}`,
		`{"startFrames":0,"endFrames":6480001}`, `{"startFrames":0,"stop":99}`,
	} {
		var s cuesheet.Segment
		if json.Unmarshal([]byte(raw), &s) == nil {
			t.Fatalf("accepted invalid segment %s", raw)
		}
	}
}
