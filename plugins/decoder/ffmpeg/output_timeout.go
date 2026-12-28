package audioffmpeg

import (
	"context"
	"io"
	"time"
)

const audioOutputIdleTimeout = 30 * time.Minute

// 播放可能随客户端读取速度持续数小时。只在下游接收音频后续期，
// 调用方的取消和解码、归一化任务各自更短的截止时间仍然生效。
func watchAudioOutput(parent context.Context, dst io.Writer) (context.Context, io.Writer, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	timer := time.AfterFunc(audioOutputIdleTimeout, func() { cancel(context.DeadlineExceeded) })
	return ctx, &audioOutput{ctx, dst, timer}, func() {
		timer.Stop()
		cancel(nil)
	}
}

type audioOutput struct {
	ctx   context.Context
	dst   io.Writer
	timer *time.Timer
}

func (w *audioOutput) Write(p []byte) (int, error) {
	if w.ctx.Err() != nil {
		return 0, context.Cause(w.ctx)
	}
	n, err := w.dst.Write(p)
	if n > 0 && err == nil && w.ctx.Err() == nil {
		w.timer.Reset(audioOutputIdleTimeout)
	}
	return n, err
}
