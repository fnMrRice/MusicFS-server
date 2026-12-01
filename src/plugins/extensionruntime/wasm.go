// Package extensionruntime 运行只通过标准输入输出与宿主通信的 WASI 插件。
package extensionruntime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

const (
	maxArtifactBytes = 16 << 20
	maxMemoryPages   = 1024 // 每页 64 KiB，单个插件最多使用 64 MiB 线性内存。
)

type Worker struct {
	Input  io.WriteCloser
	Output io.ReadCloser
	Done   <-chan struct{}
	cancel context.CancelFunc
}

// Start 编译清单加载器已验证摘要的同一份制品，在独立的运行时内执行 _start。
func Start(parent context.Context, artifact []byte) (*Worker, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if len(artifact) == 0 || len(artifact) > maxArtifactBytes {
		return nil, errors.New("invalid Wasm artifact size")
	}
	// 只继承取消信号。宿主上下文可能带有 wazero 扩展能力，不能传入插件。
	ctx, cancel := context.WithCancel(context.Background())
	stopParent := context.AfterFunc(parent, cancel)
	config := wazero.NewRuntimeConfig().WithMemoryLimitPages(maxMemoryPages).
		WithCloseOnContextDone(true).WithDebugInfoEnabled(false)
	runtime := wazero.NewRuntimeWithConfig(ctx, config)
	release := func() {
		stopParent()
		cancel()
		_ = runtime.Close(context.Background())
	}
	module, err := runtime.CompileModule(ctx, artifact)
	if err != nil {
		release()
		return nil, fmt.Errorf("compile Wasm extension: %w", err)
	}
	start := module.ExportedFunctions()["_start"]
	if start == nil || len(start.ParamTypes()) != 0 || len(start.ResultTypes()) != 0 {
		release()
		return nil, errors.New("Wasm extension must export _start()")
	}
	if _, err = wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		release()
		return nil, fmt.Errorf("initialize WASI: %w", err)
	}
	stdin, input := net.Pipe()
	output, stdout := io.Pipe()
	// fd_read/fd_write 可能正在等待宿主。关闭管道，保证取消也能中止阻塞的系统调用。
	stopIO := context.AfterFunc(ctx, func() {
		_ = stdin.Close()
		_ = stdout.CloseWithError(ctx.Err())
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer release()
		defer stopIO()
		// 不预开目录、套接字，不继承环境；默认 stderr 丢弃，stdout 专供控制协议。
		sleep := func(ns int64) {
			timer := time.NewTimer(time.Duration(ns))
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
		}
		options := wazero.NewModuleConfig().WithName("").WithStdin(newPollableInput(stdin)).WithStdout(stdout).
			WithRandSource(rand.Reader).WithSysWalltime().WithSysNanotime().WithNanosleep(sleep)
		_, runErr := runtime.InstantiateModule(ctx, module, options)
		_ = stdin.Close()
		_ = stdout.CloseWithError(runErr)
	}()
	return &Worker{Input: input, Output: output, Done: done, cancel: cancel}, nil
}

func (w *Worker) Close() error {
	w.cancel()
	<-w.Done
	return nil
}
