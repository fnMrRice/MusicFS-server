package playback_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	audioffmpeg "github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

// 曲库只有文件属性时，客户端仍需知道本次音频的终点，才能安排曲尾淡出。
func TestTrackTransitionUsesProbedDurationWhenScanHasNone(t *testing.T) {
	ffmpeg, ffprobe := os.Getenv("MUSICFS_FFMPEG"), os.Getenv("MUSICFS_FFPROBE")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("set MUSICFS_FFMPEG and MUSICFS_FFPROBE for playback duration validation")
	}
	processor, err := audioffmpeg.NewProcessor(t.Context(), audioffmpeg.Config{
		Builtin: true, FFmpegPath: ffmpeg, FFprobePath: ffprobe, MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/vbr-untagged.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	f := metadataPlaybackFixture(t, "untimed.mp3", source, processor, nil)
	client := newCueHTTP(t, f.player)
	for _, mode := range []string{"proxy", "processed"} {
		req := f.request
		req.Preferences.ForceProcessing = mode == "processed"
		d := client.post(cueSessions, "transition-"+mode, req, http.StatusCreated)
		if d.DeliveryMode != mode || d.SeekableRange == nil || d.SeekableRange.StartMs != 0 ||
			d.SeekableRange.EndMs < 8000 || d.SeekableRange.EndMs > 8100 {
			t.Fatalf("missing playback timeline for %s: %+v", mode, d.SeekableRange)
		}
		assertClientProcessing(t, d)
		if mode == "proxy" {
			if got := client.call("GET", d.StreamURL, "", nil, http.StatusOK); !bytes.Equal(got, source) {
				t.Fatal("client-side fades changed the original audio")
			}
		} else {
			at := d.SeekableRange.EndMs - 300
			seek := playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: at}
			updated := client.post(cueSessions+"/"+d.SessionID+"/seek", "transition-tail", seek, http.StatusOK)
			if updated.SeekMode != "timeRestart" || updated.PositionOriginMs != at ||
				updated.SeekableRange == nil || *updated.SeekableRange != *d.SeekableRange {
				t.Fatalf("seek changed the probed timeline: %+v", updated)
			}
		}
		client.call("DELETE", cueSessions+"/"+d.SessionID, "", nil, http.StatusNoContent)
	}
	// 切换到无探测能力的处理器后，不能把上一会话的时长带到新会话。
	f.player.UpdateAudio(nil, nil)
	unknown := client.post(cueSessions, "transition-no-probe", f.request, http.StatusCreated)
	if unknown.DeliveryMode != "proxy" || unknown.SeekableRange != nil {
		t.Fatalf("unavailable probe invented a timeline: %+v", unknown)
	}
	track, err := f.repo.FindTrack(t.Context(), "admin", f.request.SourceTrackID)
	if err != nil || track.DurationMs != nil {
		t.Fatalf("probing modified library metadata: %v, %v", track.DurationMs, err)
	}
}

// 同源曲界不更换尝试。换文件时旧会话完整结束，新来源独立定位并保留原始样本。
func TestTrackTransitionFromContinuousCueToAnotherFile(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	client := newCueHTTP(t, f.player)
	request := continuousCueRequest(f.request)
	d := client.post(cueSessions, "transition-cue", request, http.StatusCreated)
	checkCueContinuity(t, d, request, 4387, 0)
	assertClientProcessing(t, d)
	first, err := f.player.OpenStream(t.Context(), d.SessionID, d.AttemptID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	client.call("DELETE", cueSessions+"/"+d.SessionID, "", nil, http.StatusNoContent)
	if first.Context.Err() == nil {
		t.Fatal("stopping the previous file left its stream active")
	}
	client.call("GET", d.StreamURL, "", nil, http.StatusNotFound)

	req := f.request
	req.SourceTrackID = f.tracks[1].ID
	req.Preferences = playback.Preferences{DSPExecution: "client"}
	next := client.post(cueSessions, "transition-next-file", req, http.StatusCreated)
	assertClientProcessing(t, next)
	if next.SessionID == d.SessionID || next.AttemptID == d.AttemptID ||
		next.SourceTrackID != req.SourceTrackID || next.Cue != nil || next.CueNext != nil ||
		next.PositionOriginMs != 0 || next.SeekableRange == nil || next.SeekableRange.EndMs != 7000 {
		t.Fatalf("new file inherited the previous playback timeline: %+v", next)
	}
	original, err := os.ReadFile(filepath.Join(filepath.Dir(f.path), "target-0.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if got := client.call("GET", next.StreamURL, "", nil, http.StatusOK); !bytes.Equal(got, original) {
		t.Fatal("switching files altered the next file's samples")
	}
}
