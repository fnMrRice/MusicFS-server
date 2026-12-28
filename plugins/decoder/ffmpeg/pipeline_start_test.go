package audioffmpeg

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPipelineEncoderFailureLeavesDecoderUntouched(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-encoder")
	for _, stage := range []string{"pipe", "start"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			decoder := exec.CommandContext(ctx, missing)
			encoder := exec.CommandContext(ctx, missing)
			if stage == "pipe" {
				encoder.Stdin = strings.NewReader("")
			}
			_, _, err := startPipelineCommands(decoder, encoder, cancel)
			if err == nil || encoder.Process != nil {
				t.Fatal("expected encoder setup to fail")
			}
			// StdoutPipe 会在命令中保留写端。直接检查命令状态，不依赖 GC 或全进程句柄数。
			if decoder.Stdout != nil || decoder.Process != nil {
				t.Fatal("encoder failure left an unused decoder pipe or process")
			}
		})
	}
}

func TestPipelineDecoderFailureReapsEncoder(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"pipe", "start"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// 子进程不运行测试，避免依赖本机 FFmpeg。
			encoder := exec.CommandContext(ctx, executable, "-test.run=^$")
			decoder := exec.CommandContext(ctx, filepath.Join(t.TempDir(), "missing-decoder"))
			if stage == "pipe" {
				decoder.Stdout = io.Discard
			}
			_, _, err := startPipelineCommands(decoder, encoder, cancel)
			if err == nil || encoder.Process == nil || encoder.ProcessState == nil {
				t.Fatalf("decoder setup failure did not reap the encoder: %v", err)
			}
		})
	}
}
