package cuesheet_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
)

func TestMergeContinuousSegments(t *testing.T) {
	type segment = cuesheet.Segment
	first := &segment{StartFrames: 37, EndFrames: new(int64(38))}
	middle := segment{StartFrames: 38, EndFrames: new(int64(39))}
	last := segment{StartFrames: 39, EndFrames: new(int64(42))}
	for _, tc := range []struct {
		name  string
		first *segment
		next  []segment
		want  *segment
	}{
		{"full-file", nil, nil, nil},
		{"single", first, nil, first},
		{"single-to-eof", &segment{StartFrames: 8}, nil, &segment{StartFrames: 8}},
		{"consecutive", first, []segment{middle, last}, &segment{StartFrames: 37, EndFrames: new(int64(42))}},
		{"to-eof", first, []segment{middle, {StartFrames: 39}}, &segment{StartFrames: 37}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cuesheet.Merge(tc.first, tc.next)
			if err != nil || !got.Equal(tc.want) {
				t.Fatalf("merged range = %+v, err = %v, want %+v", got, err, tc.want)
			}
			if got != nil && (got == tc.first || got.EndFrames != nil && (got.EndFrames == first.EndFrames || got.EndFrames == last.EndFrames)) {
				t.Fatal("merged range aliases input")
			}
		})
	}
}

func TestMergeRejectsInvalidContinuations(t *testing.T) {
	type segment = cuesheet.Segment
	first := &segment{EndFrames: new(int64(5))}
	next := segment{StartFrames: 5, EndFrames: new(int64(6))}
	for _, tc := range []struct {
		name  string
		first *segment
		next  []segment
	}{
		{"missing-first", nil, []segment{next}},
		{"invalid-first", &segment{StartFrames: -1}, nil},
		{"empty-list", first, []segment{}},
		{"missing-end", &segment{}, []segment{next}},
		{"overlap", first, []segment{{StartFrames: 4}}},
		{"gap", first, []segment{next, {StartFrames: 7}}},
		{"reversed", first, []segment{{StartFrames: 5, EndFrames: new(int64(4))}}},
		{"open-middle", first, []segment{{StartFrames: 5}, {StartFrames: 6}}},
		{"past-limit", first, []segment{{StartFrames: 5, EndFrames: new(int64(cuesheet.MaxSegmentFrames + 1))}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := cuesheet.Merge(tc.first, tc.next); err == nil || got != nil {
				t.Fatalf("invalid range produced %+v, err = %v", got, err)
			}
		})
	}
}

func TestMergeTrackLimit(t *testing.T) {
	first := &cuesheet.Segment{EndFrames: new(int64(1))}
	next := make([]cuesheet.Segment, cuesheet.MaxContinuations+1)
	for i := range next {
		next[i] = cuesheet.Segment{StartFrames: int64(i + 1), EndFrames: new(int64(i + 2))}
	}
	got, err := cuesheet.Merge(first, next[:cuesheet.MaxContinuations])
	if err != nil || got == nil || got.EndFrames == nil || *got.EndFrames != 999 {
		t.Fatalf("999 tracks produced %+v, err = %v", got, err)
	}
	if _, err := cuesheet.Merge(first, next); err == nil {
		t.Fatal("accepted 1000 tracks")
	}
}
