package playback_test

import (
	"net/http"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/playback"
)

func TestCueRequiresSegmentCapableProcessor(t *testing.T) {
	p := &independentPCM{}
	f := recoverySetup(t, p, 0)
	f.request.Cue = &cuesheet.Segment{StartFrames: 1}
	_, err := f.player.Create(t.Context(), f.request, "independent-no-cue")
	recoveryError(t, err, "UNSUPPORTED")
	if p.processed.Load() != 0 {
		t.Fatal("non-segment processor received the original audio")
	}
}

func TestCueRecoveryKeepsOriginalSegment(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	f.request.Cue = &cuesheet.Segment{StartFrames: 150, EndFrames: new(int64(300))}
	original := f.request.Cue.Clone()
	d := f.create(t, "cue-source-recovery")
	// 修改调用方保留的输入与响应，确认不能改变服务端时间轴和缓存区间。
	*f.request.Cue.EndFrames = 450
	d.Cue.StartFrames = 0
	*d.Cue.EndFrames = 200
	d.SeekableRange.EndMs = 6000
	control := playback.ControlRequest{
		AttemptID: d.AttemptID, PositionMs: 2500,
		ObservedError: &playback.ObservedError{Code: "NETWORK"},
	}
	_, err := f.player.Control(t.Context(), d.SessionID, "recover", control, "cue-invalid-recovery")
	recoveryError(t, err, "INVALID_ARGUMENT")
	control.PositionMs = 1234
	next, err := f.player.Control(t.Context(), d.SessionID, "recover", control, "cue-recover-inside")
	if err != nil {
		t.Fatal(err)
	}
	checkCueTimeline(t, next, original, 2000, 1234)
	*next.Cue.EndFrames = 400
	stream, err := f.player.OpenStream(t.Context(), d.SessionID, next.AttemptID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	checkCueTimeline(t, stream.Description, original, 2000, 1234)
}

func TestCueShortFinalSeekProducesAudio(t *testing.T) {
	processor, _ := cacheAudioProcessor(t)
	f := recoverySetup(t, processor, 0)
	f.request.Cue = &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(150))}
	d := f.create(t, "cue-very-short-tail")
	next, err := f.player.Control(t.Context(), d.SessionID, "seek", playback.ControlRequest{
		AttemptID: d.AttemptID, PositionMs: 999,
	}, "cue-last-ms")
	if err != nil {
		t.Fatal(err)
	}
	checkCueTimeline(t, next, f.request.Cue, 1000, 999)
	body := newCueHTTP(t, f.player).call("GET", next.StreamURL, "", nil, http.StatusOK)
	if len(body) == 0 {
		t.Fatal("final millisecond was discarded")
	}
}
