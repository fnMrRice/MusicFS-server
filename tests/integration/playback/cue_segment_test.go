package playback_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const cueSessions = "/api/v1/playback/sessions"

type cueHTTP struct {
	t       *testing.T
	handler http.Handler
}

func newCueHTTP(t *testing.T, player *playback.Service) cueHTTP {
	t.Helper()
	server := api.New(api.Options{
		Auth:   auth.New("synthetic-secret", []string{"http://localhost"}),
		Ready:  func() bool { return true },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	server.RegisterPlayback(player)
	return cueHTTP{t, server}
}

func (c cueHTTP) call(method, path, key string, body any, status int) []byte {
	c.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	if path == cueSessions && status == http.StatusCreated {
		testkit.ValidateHTTP(c.t, "CreatePlayback", payload.Bytes())
	}
	req := httptest.NewRequest(method, path, &payload)
	req.Header.Set("Authorization", "Bearer synthetic-secret")
	req.Header.Set("Origin", "http://localhost")
	if key != "" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, req)
	if w.Code != status {
		c.t.Fatalf("%s %s (%s): want HTTP %d, got %d: %.500s", method, path, key, status, w.Code, w.Body.Bytes())
	}
	return w.Body.Bytes()
}

func (c cueHTTP) post(path, key string, body any, status int) playback.Description {
	c.t.Helper()
	raw := c.call("POST", path, key, body, status)
	testkit.ValidateHTTP(c.t, "Playback", raw)
	var d playback.Description
	if err := json.Unmarshal(raw, &d); err != nil {
		c.t.Fatal(err)
	}
	return d
}

func (c cueHTTP) reject(path, key string, body any, status int, code string) {
	c.t.Helper()
	raw := c.call("POST", path, key, body, status)
	var result struct{ Error struct{ Code string } }
	if err := json.Unmarshal(raw, &result); err != nil || result.Error.Code != code {
		c.t.Fatalf("%s: want %s, got %s", key, code, raw)
	}
}

func checkCueTimeline(t *testing.T, d playback.Description, cue *cuesheet.Segment, ms, position int64) {
	t.Helper()
	if !reflect.DeepEqual(d.Cue, cue) || d.DeliveryMode != "processed" || d.SeekMode != "timeRestart" ||
		d.PositionOriginMs != position || d.SeekableRange == nil || d.SeekableRange.StartMs != 0 || d.SeekableRange.EndMs != ms {
		t.Fatalf("invalid CUE playback timeline: %+v, cue %+v, range %+v", d, d.Cue, d.SeekableRange)
	}
}

func TestCueSegmentHTTPValidationAndControl(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	client := newCueHTTP(t, f.player)
	request := f.request
	request.Preferences = playback.Preferences{DSPExecution: "client"}
	request.Cue = &cuesheet.Segment{StartFrames: 150, EndFrames: new(int64(300))}
	d := client.post(cueSessions, "cue-validated", request, http.StatusCreated)
	checkCueTimeline(t, d, request.Cue, 2000, 0)

	// 直接传 JSON 字段，覆盖类型化请求无法表达的缺失值、空值及未知字段。
	for name, fields := range map[string]map[string]any{
		"null-cue":      nil,
		"missing-start": {"endFrames": 150},
		"null-start":    {"startFrames": nil},
		"null-end":      {"startFrames": 0, "endFrames": nil},
		"negative":      {"startFrames": -1},
		"fraction":      {"startFrames": 0.5},
		"empty":         {"startFrames": 75, "endFrames": 75},
		"reversed":      {"startFrames": 150, "endFrames": 75},
		"at-eof":        {"startFrames": 450},
		"past-eof":      {"startFrames": 300, "endFrames": 451},
		"unknown":       {"startFrames": 0, "endMs": 1000},
	} {
		body := map[string]any{"sourceTrackId": request.SourceTrackID, "capabilities": request.Capabilities, "preferences": request.Preferences, "cue": fields}
		client.reject(cueSessions, "cue-invalid-"+name, body, http.StatusBadRequest, "INVALID_ARGUMENT")
	}
	request.Cue = &cuesheet.Segment{StartFrames: 300}
	client.reject(cueSessions, "cue-validated", request, http.StatusConflict, "CONFLICT")
	path := cueSessions + "/" + d.SessionID
	seek := playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: 2000}
	client.reject(path+"/seek", "cue-seek-end", seek, http.StatusBadRequest, "INVALID_ARGUMENT")
	// 整轨的跨源对齐证据不足以证明另一份文件中的分轨边界。
	evidence := f.evidence(t, 1)
	cross := recoveryRequest(d, f.tracks[1].ID, &evidence)
	cross.PositionMs = 500
	client.reject(path+"/recover-source", "cue-cross-source", cross, http.StatusConflict, "RESTART_REQUIRED")
	seek.PositionMs = 500
	after := client.post(path+"/seek", "cue-seek-inside", seek, http.StatusOK)
	checkCueTimeline(t, after, d.Cue, 2000, 500)
}

func TestCueSegmentActualAudioSeekAndCache(t *testing.T) {
	processor, cfg := cacheAudioProcessor(t)
	f := recoverySetup(t, processor, 0)
	client := newCueHTTP(t, f.player)
	request := f.request
	request.Preferences = playback.Preferences{DSPExecution: "client"}
	source, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	stream := func(d playback.Description) []byte {
		t.Helper()
		return client.call("GET", d.StreamURL, "", nil, http.StatusOK)
	}
	create := func(key string, cue *cuesheet.Segment, ms int64) playback.Description {
		t.Helper()
		request.Cue = cue
		d := client.post(cueSessions, key, request, http.StatusCreated)
		checkCueTimeline(t, d, cue, ms, 0)
		return d
	}

	// markers.wav 每两秒换一次频率，三个相邻区间分别为 220、440、660 Hz。
	first := create("cue-first", &cuesheet.Segment{StartFrames: 0, EndFrames: new(int64(150))}, 2000)
	firstAudio := stream(first)
	checkCueAudio(t, cfg.FFmpegPath, firstAudio, 2000, 220)
	second := create("cue-second", &cuesheet.Segment{StartFrames: 150, EndFrames: new(int64(300))}, 2000)
	checkCueAudio(t, cfg.FFmpegPath, stream(second), 2000, 440)
	last := create("cue-last", &cuesheet.Segment{StartFrames: 300}, 2000)
	checkCueAudio(t, cfg.FFmpegPath, stream(last), 2000, 660)

	// 分别单独改变第二段的起点或终点。113 帧和 239 帧换算到整数毫秒均须向上取整。
	shortened := create("cue-shortened", &cuesheet.Segment{StartFrames: 187, EndFrames: new(int64(300))}, 1507)
	checkCueAudio(t, cfg.FFmpegPath, stream(shortened), 1507, 440)
	extended := create("cue-extended", &cuesheet.Segment{StartFrames: 150, EndFrames: new(int64(389))}, 3187)
	checkCueAudio(t, cfg.FFmpegPath, stream(extended), 3187, 440)
	// 分段内 2 秒处对应源文件 4 秒处。
	seek := playback.ControlRequest{AttemptID: extended.AttemptID, PositionMs: 2000}
	tail := client.post(cueSessions+"/"+extended.SessionID+"/seek", "cue-seek-tail", seek, http.StatusOK)
	checkCueTimeline(t, tail, extended.Cue, 3187, 2000)
	checkCueAudio(t, cfg.FFmpegPath, stream(tail), 1187, 660)

	request.Cue = nil
	original := client.post(cueSessions, "cue-whole-original", request, http.StatusCreated)
	if original.Cue != nil || original.DeliveryMode != "proxy" || original.SeekableRange == nil ||
		original.SeekableRange.EndMs != 6000 || !bytes.Equal(stream(original), source) {
		t.Fatalf("whole-file playback changed: %+v", original)
	}
	request.Preferences.ForceProcessing = true
	whole := client.post(cueSessions, "cue-whole-processed", request, http.StatusCreated)
	if whole.Cue != nil || whole.DeliveryMode != "processed" || whole.SeekableRange == nil || whole.SeekableRange.EndMs != 6000 {
		t.Fatalf("unexpected whole-file processing timeline: %+v", whole)
	}
	checkCueAudio(t, cfg.FFmpegPath, stream(whole), 6000, 220)
	records, err := f.repo.ListProcessedCache(t.Context())
	if err != nil || len(records) != 7 {
		t.Fatalf("expected separate cache entries for five segments, seek and whole file, got %d: %v", len(records), err)
	}

	request.Preferences.ForceProcessing = false
	replay := create("cue-first-replay", first.Cue, 2000)
	checkCueCacheReplay(t, f, cfg.WorkDir, replay, firstAudio)
}

func checkCueCacheReplay(t *testing.T, f recoveryFixture, workDir string, replay playback.Description, want []byte) {
	t.Helper()
	// 每次启动都从内存中的已核准镜像创建进程。临时移走本测试独占的空工作目录，
	// 保留原始工具和音频文件，用未缓存的定位请求确认确实无法启动新进程。
	paused := workDir + ".disabled"
	if err := os.Rename(workDir, paused); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(paused, workDir); err != nil {
			t.Error(err)
		}
	})
	got := newCueHTTP(t, f.player).call("GET", replay.StreamURL, "", nil, http.StatusOK)
	if !bytes.Equal(got, want) {
		t.Fatal("cached CUE stream did not reproduce its original bytes")
	}
	cold, err := f.player.Control(t.Context(), replay.SessionID, "seek",
		playback.ControlRequest{AttemptID: replay.AttemptID, PositionMs: 500}, "cue-uncached-position")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := processedBytes(t, f, cold); len(body) != 0 || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uncached playback should require the missing worker directory: got %d bytes, %v", len(body), err)
	}
}

func checkCueAudio(t *testing.T, ffmpeg string, encoded []byte, ms int, hz float64) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-i", "pipe:0", "-f", "f32le", "-ac", "1", "-ar", "48000", "pipe:1")
	cmd.Stdin = bytes.NewReader(encoded)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("decode CUE audio: %v %s", err, stderr.String())
	}
	// 容许 MP3 编码器延迟及尾部补帧。避开头尾淡入淡出，检查 250–750 ms 的主频。
	duration := float64(len(raw)) / 4 / 48
	if math.Abs(duration-float64(ms)) > 100 {
		t.Fatalf("expected %d ms of audio at %.0f Hz, decoded %.3f ms", ms, hz, duration)
	}
	energy := func(freq float64) float64 {
		var re, im float64
		for i := 12000; i < 36000; i++ {
			sample := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:])))
			sin, cos := math.Sincos(2 * math.Pi * freq * float64(i) / 48000)
			re += sample * cos
			im += sample * sin
		}
		return re*re + im*im
	}
	power := energy(hz)
	for _, other := range []float64{220, 440, 660} {
		if other != hz && !(power > 1 && power > 100*energy(other)) {
			t.Fatalf("expected %.0f Hz marker in %.3f ms of decoded CUE audio", hz, duration)
		}
	}
}
