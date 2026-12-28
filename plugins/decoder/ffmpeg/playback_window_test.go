package audioffmpeg

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestCuePlaybackBounds(t *testing.T) {
	end := int64(76)
	for _, tc := range []struct {
		start int64
		end   *int64
		ms    int64
		valid bool
	}{
		{75, &end, 13, true},
		{75, &end, 14, false},
		{1, &end, 999, true},
		{1, &end, 1000, false},
		{1, &end, -1, false},
		{1, &end, math.MaxInt64, false},
		{76, &end, 0, false},
		{math.MaxInt64, nil, 0, false},
		{cuesheet.MaxSegmentFrames - 75, nil, 999, true},
		{cuesheet.MaxSegmentFrames - 75, nil, 1000, false},
	} {
		plan := Plan{Cue: &cuesheet.Segment{StartFrames: tc.start, EndFrames: tc.end}, PositionMs: tc.ms}
		if got := validPlaybackPosition(plan); got != tc.valid {
			t.Errorf("start=%d end=%v position=%d valid=%t want=%t", tc.start, tc.end, tc.ms, got, tc.valid)
		}
	}
}

func TestCueInputSeekAndDSPOrigin(t *testing.T) {
	r := StartRequest{Plan: Plan{Cue: &cuesheet.Segment{StartFrames: 4500*75 + 23}, PositionMs: 120137}, InputURL: "input"}
	for _, tc := range []struct {
		stateless bool
		seek      string
		window    pcmWindow
	}{
		{true, "4618", pcmWindow{StartFrame: 120137 * 48}},
		{false, "4499", pcmWindow{DiscardFrames: 120137 * 48}},
	} {
		args, window := decoderInput(nil, r, tc.stateless, 48000)
		if len(args) < 4 || !slices.Equal(args[:4], []string{"-ss", tc.seek, "-i", r.InputURL}) || window != tc.window {
			t.Fatalf("stateless=%t: got args=%v window=%+v", tc.stateless, args, window)
		}
	}
}

func TestCueWorkerRejectsMethodMismatchAndPastEnd(t *testing.T) {
	w := &audioWorker{ready: true, taskID: "task"}
	end := int64(76)
	cue := &cuesheet.Segment{StartFrames: 1, EndFrames: &end}
	for _, tc := range []struct {
		method string
		cue    *cuesheet.Segment
		ms     int64
	}{
		{"audio.prepare", cue, 0},
		{"audio.start", cue, 0},
		{"audio.cue.prepare", nil, 0},
		{"audio.cue.start", nil, 0},
		{"audio.cue.prepare", cue, 1000},
		{"audio.cue.start", cue, 1000},
	} {
		raw, err := json.Marshal(StartRequest{Plan: Plan{TaskID: w.taskID, AssetID: "asset", Profile: "mp3-128", Cue: tc.cue, PositionMs: tc.ms}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.handle(t.Context(), tc.method, raw); err == nil || !strings.Contains(err.Error(), "invalid audio plan") {
			t.Errorf("method=%s cue=%+v ms=%d: got %v", tc.method, tc.cue, tc.ms, err)
		}
	}
}

func TestCueProcessorRejectsWorkerWithoutCueMethod(t *testing.T) {
	// 通过真实 RPC 帧模拟仅支持整轨的进程，不能回退到会忽略 cue 的整轨方法。
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	host, worker := net.Pipe()
	legacy := pluginproto.NewPeer(ctx, worker, worker, "w-", func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "audio.prepare" || method == "audio.start" {
			return true, nil
		}
		return nil, pluginproto.Failure("UNSUPPORTED", method)
	})
	defer legacy.Close()
	peer := pluginproto.NewPluginHostPeer(ctx, host, host, nil)
	defer peer.Close()
	r := StartRequest{Plan: Plan{Cue: &cuesheet.Segment{StartFrames: 1}}}
	if err := r.execute(ctx, peer); err == nil || err.Error() != "UNSUPPORTED: audio.cue.prepare" {
		t.Fatalf("expected rejection before playback, got %v", err)
	}
	r.Plan.Cue = nil
	if err := r.execute(ctx, peer); err != nil {
		t.Fatalf("normal playback failed: %v", err)
	}
}
