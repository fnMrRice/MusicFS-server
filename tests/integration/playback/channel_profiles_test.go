package playback_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"testing"
)

func assertSurroundEncoded(t *testing.T, ffprobe string, encoded []byte, channels int) {
	t.Helper()
	command := exec.Command(ffprobe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=codec_name,channels,sample_rate", "-of", "json", "pipe:0")
	command.Stdin = bytes.NewReader(encoded)
	raw, err := command.Output()
	var metadata struct {
		Streams []struct {
			Codec      string `json:"codec_name"`
			Channels   int    `json:"channels"`
			SampleRate string `json:"sample_rate"`
		} `json:"streams"`
	}
	if err != nil || json.Unmarshal(raw, &metadata) != nil || len(metadata.Streams) != 1 || metadata.Streams[0].Codec != "opus" || metadata.Streams[0].Channels != channels || metadata.Streams[0].SampleRate != "48000" {
		t.Fatalf("encoded output does not match the advertised surround profile: %s %v", raw, err)
	}
}
