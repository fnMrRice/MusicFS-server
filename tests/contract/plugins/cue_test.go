package plugins_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestCueAudioMethodsRequireExplicitSegment(t *testing.T) {
	root := "http://127.0.0.1:12345/" + strings.Repeat("b", 48)
	req := audioffmpeg.StartRequest{
		Plan:       audioffmpeg.Plan{TaskID: "cue-task", AssetID: "asset", Profile: "mp3-128"},
		FFmpegPath: "ffmpeg", FFmpegSHA256: strings.Repeat("a", 64),
		InputURL: root + "/input", OutputURL: root + "/output",
	}
	schema := testkit.ContractSchema(t, "plugin", "Request")
	for _, segment := range []*cuesheet.Segment{nil, {StartFrames: 0, EndFrames: new(int64(40))}, {StartFrames: 40}} {
		req.Plan.Cue = segment
		params, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"audio.prepare", "audio.start", "audio.cue.prepare", "audio.cue.start"} {
			envelope := pluginproto.Envelope{JSONRPC: "2.0", ID: "h-1", Method: method, Params: params}
			raw, err := json.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			err = schema.Validate(testkit.DecodeJSON(t, raw))
			if (err == nil) != (strings.HasPrefix(method, "audio.cue.") == (segment != nil)) {
				t.Fatalf("method %s mismatched with segment %+v: %v", method, segment, err)
			}
		}
	}
}
