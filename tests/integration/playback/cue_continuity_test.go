package playback_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func continuousCueRequest(r playback.CreateRequest) playback.CreateRequest {
	r.Preferences = playback.Preferences{DSPExecution: "client"}
	// 切点落在 markers.wav 的稳定音调中，避开每两秒一次的淡入淡出。
	r.Cue = &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(143))}
	r.CueNext = []cuesheet.Segment{
		{StartFrames: 143, EndFrames: new(int64(286))},
		{StartFrames: 286, EndFrames: new(int64(404))},
	}
	return r
}

func checkCueContinuity(t *testing.T, d playback.Description, r playback.CreateRequest, ms, position int64) {
	t.Helper()
	checkCueTimeline(t, d, r.Cue, ms, position)
	if d.SourceTrackID != r.SourceTrackID || len(d.CueNext) != len(r.CueNext) {
		t.Fatalf("CUE sequence changed: source %s, got %d following tracks, want %d", d.SourceTrackID, len(d.CueNext), len(r.CueNext))
	}
	for i := range r.CueNext {
		if !d.CueNext[i].Equal(&r.CueNext[i]) {
			t.Fatalf("CUE boundaries changed for track %d", i+2)
		}
	}
}

func TestCueContinuityHTTP(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	client := newCueHTTP(t, f.player)
	r := continuousCueRequest(f.request)
	r.CueNext[1].EndFrames = nil
	d := client.post(cueSessions, "continuous-open", r, http.StatusCreated)
	checkCueContinuity(t, d, r, 5000, 0)
	retry := client.post(cueSessions, "continuous-open", r, http.StatusCreated)
	checkCueContinuity(t, retry, r, 5000, 0)
	if retry.SessionID != d.SessionID || retry.AttemptID != d.AttemptID {
		t.Fatal("retry with identical CUE sequence created a second playback attempt")
	}
	// 仅移动后两曲之间的切点。合并后的音频相同，但创建请求中的曲目边界不同。
	changed := continuousCueRequest(f.request)
	*changed.CueNext[0].EndFrames = 285
	changed.CueNext[1] = cuesheet.Segment{StartFrames: 285}
	client.reject(cueSessions, "continuous-open", changed, http.StatusConflict, "CONFLICT")
	client.reject(cueSessions+"/"+d.SessionID+"/seek", "continuous-at-end",
		playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: 5000}, http.StatusBadRequest, "INVALID_ARGUMENT")

	for _, tc := range []struct {
		name  string
		first *cuesheet.Segment
		next  any
	}{
		{"missing-first", nil, r.CueNext},
		{"open-first", &cuesheet.Segment{StartFrames: 75}, r.CueNext},
		{"null", r.Cue, nil},
		{"empty", r.Cue, []cuesheet.Segment{}},
		{"null-track", r.Cue, []any{nil}},
		{"foreign-source", r.Cue, []any{map[string]any{"startFrames": 143, "sourceTrackId": f.tracks[1].ID}}},
		{"gap", r.Cue, []cuesheet.Segment{{StartFrames: 144}}},
		{"overlap", r.Cue, []cuesheet.Segment{{StartFrames: 142}}},
		{"open-middle", r.Cue, []cuesheet.Segment{{StartFrames: 143}, r.CueNext[1]}},
		{"later-gap", r.Cue, []cuesheet.Segment{r.CueNext[0], {StartFrames: 287}}},
		{"empty-last", r.Cue, []cuesheet.Segment{r.CueNext[0], {StartFrames: 286, EndFrames: new(int64(286))}}},
		{"past-eof", r.Cue, []cuesheet.Segment{r.CueNext[0], {StartFrames: 286, EndFrames: new(int64(451))}}},
		{"start-at-eof", r.Cue, []cuesheet.Segment{{StartFrames: 143, EndFrames: new(int64(450))}, {StartFrames: 450}}},
		{"start-past-eof", r.Cue, []cuesheet.Segment{{StartFrames: 143, EndFrames: new(int64(451))}, {StartFrames: 451}}},
	} {
		body := map[string]any{
			"sourceTrackId": r.SourceTrackID, "capabilities": r.Capabilities,
			"preferences": r.Preferences, "cueNext": tc.next,
		}
		if tc.first != nil {
			body["cue"] = tc.first
		}
		client.reject(cueSessions, "continuous-invalid-"+tc.name, body, http.StatusBadRequest, "INVALID_ARGUMENT")
	}
}

func TestCueContinuityMaxTracks(t *testing.T) {
	// 延长到 14 秒，确保第 1000 曲也在音源以内，隔离曲数上限与文件长度校验。
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	p := &audioffmpeg.Processor{Capabilities: syntheticAudioCapabilities(strings.Repeat("a", 64))}
	f := metadataPlaybackFixture(t, "long.wav", shiftWave(t, wave, 8000), p, nil)
	client := newCueHTTP(t, f.player)
	r := f.request
	r.Cue = &cuesheet.Segment{EndFrames: new(int64(1))}
	for start := int64(1); start <= 998; start++ {
		r.CueNext = append(r.CueNext, cuesheet.Segment{StartFrames: start, EndFrames: new(start + 1)})
	}
	d := client.post(cueSessions, "continuous-999", r, http.StatusCreated)
	checkCueContinuity(t, d, r, 13320, 0)
	r.CueNext = append(r.CueNext, cuesheet.Segment{StartFrames: 999, EndFrames: new(int64(1000))})
	client.reject(cueSessions, "continuous-1000", r, http.StatusBadRequest, "INVALID_ARGUMENT")
}

func TestCueContinuitySnapshots(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	r := continuousCueRequest(f.request)
	want := continuousCueRequest(f.request)
	d, err := f.player.Create(t.Context(), r, "continuous-snapshot")
	if err != nil {
		t.Fatal(err)
	}
	checkCueContinuity(t, d, want, 4387, 0)
	// 输入和返回值中的切片与每个终点指针都应独立于当前会话。
	r.CueNext[0].StartFrames++
	*r.CueNext[1].EndFrames = 444
	d.CueNext[1].StartFrames--
	*d.CueNext[0].EndFrames = 285
	after, err := f.player.Control(t.Context(), d.SessionID, "seek",
		playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: 1080}, "continuous-snapshot-seek")
	if err != nil {
		t.Fatal(err)
	}
	checkCueContinuity(t, after, want, 4387, 1080)
	*after.CueNext[1].EndFrames = 400
	stream, err := f.player.OpenStream(t.Context(), after.SessionID, after.AttemptID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	checkCueContinuity(t, stream.Description, want, 4387, 1080)
}

func TestCueContinuityActualAudioSeekRecoveryAndCache(t *testing.T) {
	processor, cfg := cacheAudioProcessor(t)
	f := recoverySetup(t, processor, 0)
	client := newCueHTTP(t, f.player)
	r := continuousCueRequest(f.request)
	// 合并后共 329 帧，按整个区间上取整到 4387 ms。逐曲上取整相加会多出 1 ms。
	d := client.post(cueSessions, "continuous-audio", r, http.StatusCreated)
	checkCueContinuity(t, d, r, 4387, 0)
	full := client.call("GET", d.StreamURL, "", nil, http.StatusOK)
	checkCueAudio(t, cfg.FFmpegPath, full, 4387, 220)

	// 对照组直接读合成 WAV，单独启动 worker 只裁一次。绕开会话及其缓存，
	// 逐字节比较整条编码流，任何接缝补静音、重编码或跳样都将改变输出。
	source, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := processor.ForPlayback().SelectSourceChannels(2, false).SelectSourceBitrate(int64(d.OutputProfile.BitrateBps))
	if err != nil {
		t.Fatal(err)
	}
	merged := &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(404))}
	compare := func(got []byte, interval *cuesheet.Segment, at int64, task string) {
		t.Helper()
		plan := audiotypes.Plan{TaskID: task, AssetID: d.AssetID, Profile: d.OutputProfile.ID, Cue: interval, PositionMs: at}
		var want bytes.Buffer
		if err := reference.Process(t.Context(), plan, bytes.NewReader(source), int64(len(source)), &want); err != nil {
			t.Fatal(err)
		}
		if want.Len() == 0 || !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("CUE stream at %d ms differs from one uninterrupted encode: got %d bytes, want %d", at, len(got), want.Len())
		}
	}
	compare(full, merged, 0, "continuous-reference")

	// 进度始终相对首曲。1080 ms 是第二曲，3040 ms 已在第三曲。
	path := cueSessions + "/" + d.SessionID
	seek := playback.ControlRequest{AttemptID: d.AttemptID, PositionMs: 1080}
	second := client.post(path+"/seek", "continuous-seek", seek, http.StatusOK)
	checkCueContinuity(t, second, r, 4387, 1080)
	secondAudio := client.call("GET", second.StreamURL, "", nil, http.StatusOK)
	checkCueAudio(t, cfg.FFmpegPath, secondAudio, 3307, 440)
	compare(secondAudio, merged, 1080, "continuous-reference-seek")

	recoverRequest := playback.ControlRequest{AttemptID: second.AttemptID, PositionMs: 3040,
		ObservedError: &playback.ObservedError{Code: "NETWORK", Message: "Synthetic interruption"}}
	third := client.post(path+"/recover", "continuous-recover", recoverRequest, http.StatusOK)
	checkCueContinuity(t, third, r, 4387, 3040)
	thirdAudio := client.call("GET", third.StreamURL, "", nil, http.StatusOK)
	checkCueAudio(t, cfg.FFmpegPath, thirdAudio, 1347, 660)
	compare(thirdAudio, merged, 3040, "continuous-reference-recover")

	records, err := f.repo.ListProcessedCache(t.Context())
	if err != nil || len(records) != 3 {
		t.Fatalf("expected one cache entry per position, got %d: %v", len(records), err)
	}
	for _, record := range records {
		if b := record.Identity.Cue; b.StartFrames != 75 || b.EndFrames != 404 {
			t.Fatalf("cache lost the merged CUE bounds: %+v", b)
		}
	}

	// 只接一曲并省略末曲终点，音频应延续到文件末尾，不能命中之前的有界缓存。
	open := continuousCueRequest(f.request)
	open.CueNext = []cuesheet.Segment{{StartFrames: 143}}
	untilEOF := client.post(cueSessions, "continuous-until-eof", open, http.StatusCreated)
	checkCueContinuity(t, untilEOF, open, 5000, 0)
	openAudio := client.call("GET", untilEOF.StreamURL, "", nil, http.StatusOK)
	checkCueAudio(t, cfg.FFmpegPath, openAudio, 5000, 220)
	compare(openAudio, &cuesheet.Segment{StartFrames: 75}, 0, "continuous-reference-eof")

	// 独立对照完成后才验证复用。单段请求应能在 worker 停用后读到连续三曲的缓存。
	r.Cue, r.CueNext = merged, nil
	single := client.post(cueSessions, "continuous-cache-hit", r, http.StatusCreated)
	checkCueContinuity(t, single, r, 4387, 0)
	checkCueCacheReplay(t, f, cfg.WorkDir, single, full)
}
