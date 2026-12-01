package extensionruntime_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionruntime"
)

func buildWASI(t *testing.T) []byte {
	t.Helper()
	goName := "go"
	if runtime.GOOS == "windows" {
		goName += ".exe"
	}
	artifact := filepath.Join(t.TempDir(), "stdio.wasm")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", goName), "build", "-mod=readonly", "-o", artifact, "../../testapps/wasm-stdio")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build WASI fixture: %v\n%s", err, out)
	}
	wasm, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatal(err)
	}
	return wasm
}

func TestWASIWorker(t *testing.T) {
	artifact := buildWASI(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("MUSICFS_TEST_EXTENSION_PRIVATE", "host-only")
	private := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(private, []byte("host-only"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"blocked-read", "blocked-write", "spin", "peer"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			worker, err := extensionruntime.Start(ctx, artifact)
			if err != nil {
				t.Fatal(err)
			}
			defer worker.Close()
			if err := json.NewEncoder(worker.Input).Encode(map[string]string{"file": private, "address": listener.Addr().String()}); err != nil {
				t.Fatal(err)
			}
			var visible struct{ File, Network, Environment bool }
			if err := json.NewDecoder(worker.Output).Decode(&visible); err != nil {
				t.Fatal(err)
			}
			if visible.File || visible.Network || visible.Environment {
				t.Fatalf("host resources visible in module: %+v", visible)
			}
			if mode == "peer" {
				if err := json.NewEncoder(worker.Input).Encode(mode); err != nil {
					t.Fatal(err)
				}
				peer := pluginproto.NewPeer(ctx, worker.Output, worker.Input, "h-", func(_ context.Context, method string, _ json.RawMessage) (any, error) {
					if method != "host.state.get" {
						return nil, pluginproto.Failure("UNSUPPORTED", "unknown method")
					}
					return "private", nil
				})
				defer peer.Close()
				var reply string
				if err := peer.Call(ctx, "provider.probe", struct{}{}, &reply); err != nil || reply != "private" {
					t.Fatalf("nested RPC: %q %v", reply, err)
				}
			} else if mode != "blocked-read" {
				if err := json.NewEncoder(worker.Input).Encode(mode); err != nil {
					t.Fatal(err)
				}
				var ready [1]byte
				if _, err := io.ReadFull(worker.Output, ready[:]); err != nil || ready[0] != '!' {
					t.Fatalf("module did not reach %s: %q %v", mode, ready, err)
				}
			}
			cancel()
			select {
			case <-worker.Done:
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled module did not stop")
			}
		})
	}
}

func TestRejectInvalidModule(t *testing.T) {
	// 仅含头部的合法空模块缺少 WASI 命令入口。
	if _, err := extensionruntime.Start(t.Context(), []byte("\x00asm\x01\x00\x00\x00")); err == nil {
		t.Fatal("Wasm module without command entry was accepted")
	}
}

func TestLinearMemoryLimit(t *testing.T) {
	// 最小的 WASI 命令导出空的 _start 和一个 1025 页的初始内存。
	wasm := []byte{
		0x00, 'a', 's', 'm', 1, 0, 0, 0,
		1, 4, 1, 0x60, 0, 0, // 类型 () -> ()。
		3, 2, 1, 0, // 一个函数。
		5, 4, 1, 0, 0x81, 8, // 一个只有最小页数限制的内存。
		7, 10, 1, 6, '_', 's', 't', 'a', 'r', 't', 0, 0,
		10, 4, 1, 2, 0, 0x0b,
	}
	if worker, err := extensionruntime.Start(t.Context(), wasm); err == nil {
		worker.Close()
		t.Fatal("module exceeding 64 MiB linear memory was accepted")
	}
	wasm[22] = 0x80 // 同一份模块将最小页数降至 1024。
	worker, err := extensionruntime.Start(t.Context(), wasm)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	<-worker.Done
}
