package stream_test

import (
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/playback/stream"
)

func TestRangeSyntaxIsSeparateFromSatisfiability(t *testing.T) {
	for _, value := range []string{
		"", "bytes=0-1", "bytes=0-", "bytes=-32", "bytes=0-1, 8-20", "bytes=999999999-", "bytes=-0",
		"bytes=9223372036854775807-", "bytes=" + strings.Repeat("0-1,", 15) + "0-1",
	} {
		if err := stream.ValidateRangeHeader(value); err != nil {
			t.Errorf("valid byte-range syntax %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{
		"none", "units=0-1", "bytes=", "bytes=-", "bytes=3-2", "bytes=0-1,", "bytes=+1-2", "bytes=--1",
		"bytes=0-1-2", "bytes=1 -2", "bytes=9223372036854775808-", "bytes=" + strings.Repeat("0-1,", 16) + "0-1",
	} {
		if err := stream.ValidateRangeHeader(value); err == nil {
			t.Errorf("invalid byte-range syntax %q accepted", value)
		}
	}
}

func BenchmarkValidateRangeHeader(b *testing.B) {
	for _, tc := range []struct {
		name    string
		header  string
		invalid bool
	}{
		{"single", "bytes=65536-131071", false},
		{"sixteen", "bytes=" + strings.Repeat("0-1,", 15) + "0-1", false},
		{"excessive", "bytes=" + strings.Repeat("0-1,", 8000) + "0-1", true},
		{"emptySegments", "bytes=" + strings.Repeat(",", 32000), true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := stream.ValidateRangeHeader(tc.header); (err != nil) != tc.invalid {
					b.Fatalf("unexpected validation result: %v", err)
				}
			}
		})
	}
}
