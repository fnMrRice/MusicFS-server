package audioffmpeg

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
)

func TestProcessorCueSingleFrameWithBuiltinWorker(t *testing.T) {
	r := pipelineFixture(t)
	profile, _ := ProfileByID(r.Plan.Profile)
	p := &Processor{
		config:       Config{Builtin: true, InstanceID: "16b003e5-1bab-52bb-be10-0e83ec1c40ea", FFmpegPath: r.FFmpegPath, DisableChannelMix: true, DisableEffects: true},
		Capabilities: Capabilities{Profiles: []Profile{profile}, FFmpegSHA256: r.FFmpegSHA256, DecodeOutputs: []string{DecodeSigned16}},
		slots:        make(chan struct{}, 1),
	}
	if !p.RuntimeCapabilities().Cue {
		t.Fatal("CUE support is missing from runtime capabilities")
	}
	wave, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	end := int64(98)
	plan := Plan{TaskID: "task", AssetID: "asset", Profile: profile.ID, Cue: &cuesheet.Segment{StartFrames: 97, EndFrames: &end}, PositionMs: 13, DecodeOutput: DecodeSigned16}
	pcm := runPipelineTool(t, r.FFmpegPath, wave, "-v", "error", "-i", "pipe:0", "-f", "f32le", "pipe:1")
	// 13 ms 后仍有 16 个样本，若先将分段时长截断为毫秒会误报越界。
	want := runPipelineTool(t, r.FFmpegPath, pcm[(98*640-16)*8:98*640*8], encoderArguments(profile)...)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var got bytes.Buffer
	if err := p.Process(ctx, plan, bytes.NewReader(wave), int64(len(wave)), &got); err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 || !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("single-frame CUE playback differs: got=%d want=%d", got.Len(), len(want))
	}
}

func TestPipelineCueMatchesIsolatedTrack(t *testing.T) {
	request := pipelineFixture(t)
	pcm := runPipelineTool(t, request.FFmpegPath, nil, "-v", "error", "-i", request.InputURL, "-ac", "2", "-ar", "48000", "-f", "f32le", "pipe:1")
	profile, _ := ProfileByID(request.Plan.Profile)
	end := int64(361)
	reverb := audio.NodeSpec{Name: "reverb", Version: 1, Params: map[string]float64{"wet": 0.65, "roomSize": 0.8}}
	for _, tc := range []struct {
		name string
		cue  cuesheet.Segment
		seek int64
		dsp  []audio.NodeSpec
	}{
		{"fractional start and end", cuesheet.Segment{StartFrames: 98, EndFrames: &end}, 0, nil},
		{"relative seek", cuesheet.Segment{StartFrames: 98, EndFrames: &end}, 2137, nil},
		{"stateful seek", cuesheet.Segment{StartFrames: 98, EndFrames: &end}, 137, []audio.NodeSpec{reverb}},
		{"last track", cuesheet.Segment{StartFrames: 361}, 113, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request
			r.Plan.Cue, r.Plan.PositionMs, r.DSPChain = &tc.cue, tc.seek, tc.dsp
			// 独立参考先按整数样本截取音轨，再从段首建立 DSP 历史，最后裁掉 seek 前缀。
			const bytesPerCueFrame = 640 * 8
			limit := int64(len(pcm))
			if tc.cue.EndFrames != nil {
				limit = *tc.cue.EndFrames * bytesPerCueFrame
			}
			isolated := pcm[tc.cue.StartFrames*bytesPerCueFrame : limit]
			processed := processReferencePCM(t, isolated, tc.dsp)
			want := runPipelineTool(t, request.FFmpegPath, processed[tc.seek*48*8:], encoderArguments(profile)...)
			var got bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if err := Pipeline(ctx, r, &got); err != nil {
				t.Fatal(err)
			}
			if len(want) == 0 || !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("CUE playback differs from isolated track: got=%d want=%d", got.Len(), len(want))
			}
		})
	}
}

func TestCueResamplingExcludesAdjacentAudio(t *testing.T) {
	r := pipelineFixture(t)
	// 逐样本变化的 44.1 kHz 双声道测试信号，能检测一帧偏移和重采样边界串音。
	raw := make([]byte, 6*44100*4)
	random := rand.NewPCG(11, 23)
	for i := 0; i < len(raw); i += 8 {
		binary.LittleEndian.PutUint64(raw[i:], random.Uint64())
	}
	flacPath := filepath.Join(t.TempDir(), "disc.flac")
	sourceArgs := []string{"-v", "error", "-f", "s16le", "-ac", "2", "-ar", "44100", "-i", "pipe:0"}
	runPipelineTool(t, r.FFmpegPath, raw, append(sourceArgs, "-c:a", "flac", flacPath)...)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeFile(w, req, flacPath)
	}))
	defer server.Close()
	end := int64(401)
	r.Plan.Cue, r.InputURL = &cuesheet.Segment{StartFrames: 97, EndFrames: &end}, server.URL
	isolated := raw[97*588*4 : end*588*4]
	want := runPipelineTool(t, r.FFmpegPath, isolated, append(sourceArgs, "-ar", "48000", "-f", "f32le", "pipe:1")...)
	if len(want) != (401-97)*640*8 {
		t.Fatalf("invalid PCM reference length: %d", len(want))
	}
	assertCuePCM(t, r, want)
}

func TestCueMP3DecodedBoundary(t *testing.T) {
	r := pipelineFixture(t)
	disc := filepath.Join(t.TempDir(), "disc.mp3")
	runPipelineTool(t, r.FFmpegPath, nil, "-v", "error", "-i", r.InputURL, "-c:a", "libmp3lame", "-q:a", "2", disc)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeFile(w, req, disc)
	}))
	defer server.Close()
	end := int64(401)
	r.Plan.Cue, r.InputURL = &cuesheet.Segment{StartFrames: 150, EndFrames: &end}, server.URL
	raw := runPipelineTool(t, r.FFmpegPath, nil, "-v", "error", "-i", r.InputURL, "-f", "f32le", "pipe:1")
	// 整秒起点能检出直接从该点解码时，MP3 跨帧历史缺失造成的波形偏差。
	assertCuePCM(t, r, raw[150*640*8:end*640*8])
}

func assertCuePCM(t *testing.T, r StartRequest, want []byte) {
	t.Helper()
	for _, ms := range []int64{0, 2137} {
		r.Plan.PositionMs = ms
		args, _ := decoderInput([]string{"-v", "error"}, r, true, 48000)
		got := runPipelineTool(t, r.FFmpegPath, nil, append(args, "-f", "f32le", "pipe:1")...)
		expected := want[ms*48*8:]
		if !bytes.Equal(got, expected) {
			t.Errorf("decoded CUE differs from isolated track at %d ms: got=%d want=%d", ms, len(got), len(expected))
		}
	}
}
