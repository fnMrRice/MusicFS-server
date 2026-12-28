package processedcache_test

import (
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/playback/processedcache"
)

func TestCueCacheKeyIncludesBothFrameBoundsAndRelativeSeek(t *testing.T) {
	seen := make(map[string]bool)
	for _, segment := range []*cuesheet.Segment{
		nil, {}, {StartFrames: 1},
		{StartFrames: 1, EndFrames: new(int64(2))},
		{StartFrames: 0, EndFrames: new(int64(2))},
		{StartFrames: 1, EndFrames: new(int64(3))},
	} {
		id := identity()
		id.Cue = processedcache.Bounds(segment)
		for _, position := range []int64{0, 13} {
			id.PositionMs = position
			key, err := id.Key()
			if err != nil || seen[key] {
				t.Fatalf("invalid or duplicate key for %+v: %v", id, err)
			}
			seen[key] = true
			raw, err := json.Marshal(id)
			var restored processedcache.Identity
			if err != nil || json.Unmarshal(raw, &restored) != nil || restored != id {
				t.Fatalf("cache identity did not survive serialization: %s", raw)
			}
		}
	}
	for _, b := range []processedcache.CueBounds{
		{StartFrames: -1, EndFrames: 5}, {StartFrames: 2, EndFrames: 2},
		{EndFrames: cuesheet.MaxSegmentFrames + 1}, {StartFrames: 1, EndFrames: 2},
	} {
		id := identity()
		id.PositionMs, id.Cue = 14, b
		if _, err := id.Key(); err == nil {
			t.Fatalf("accepted invalid interval or seek %+v", b)
		}
	}
}
