package audioffmpeg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"

	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionruntime"
)

// 每个任务使用已核准的内容启动，防止原始路径在校验后被替换。
func (p *Processor) workerCommand(ctx context.Context) (*exec.Cmd, func(), error) {
	cfg := p.config
	image := cfg.ApprovedWorker
	if len(image) == 0 {
		return nil, nil, fmt.Errorf("ACCESS_DENIED: unsandboxed worker approval required")
	}
	hash := sha256.Sum256(image)
	if hex.EncodeToString(hash[:]) != cfg.WorkerSHA256 {
		return nil, nil, fmt.Errorf("ACCESS_DENIED: approved worker checksum differs")
	}
	dir, err := os.MkdirTemp(cfg.WorkDir, "ffmpeg-worker-")
	if err != nil {
		return nil, nil, err
	}
	path, err := extensionruntime.NativeExecutable(dir, image)
	if err != nil {
		os.Remove(dir)
		return nil, nil, err
	}
	cleanup := func() { os.Remove(path); os.Remove(dir) }
	return exec.CommandContext(ctx, path, cfg.WorkerArgs...), cleanup, nil
}
