package pluginproto

import (
	"encoding/binary"
	"io"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// WASI Preview 1 的 poll_oneoff 使用 48 字节 subscription 和 32 字节 event。
//
//go:wasmimport wasi_snapshot_preview1 poll_oneoff
//go:noescape
func pollOneoff(subscriptions, events unsafe.Pointer, count uint32, ready *uint32) uint32

type wasiRPCInput struct {
	peer  *Peer
	stdin *os.File
}

func (p *Peer) frameReader(r io.Reader) io.Reader {
	if f, ok := r.(*os.File); ok && f == os.Stdin {
		return wasiRPCInput{p, f}
	}
	return r
}

// Go WASI 只有一个系统线程。等待新帧期间需让出执行机会，
// 使正在处理的请求、反向 RPC 和取消通知可以继续运行。
func (r wasiRPCInput) Read(buf []byte) (int, error) {
	var subscriptions [2][48]byte
	const fdRead = 1
	subscriptions[0][8] = fdRead // 事件类型 fd_read，描述符为 0。
	subscriptions[1][16] = 1     // 事件类型 clock，使用单调时钟。
	for {
		runtime.Gosched()
		if err := r.peer.ctx.Err(); err != nil {
			return 0, err
		}
		wait := 250 * time.Millisecond
		r.peer.mu.Lock()
		if len(r.peer.active)+len(r.peer.pending) > 0 {
			wait = 5 * time.Millisecond
		}
		r.peer.mu.Unlock()
		binary.LittleEndian.PutUint64(subscriptions[1][24:], uint64(wait))
		var events [2][32]byte
		var ready uint32
		if errno := pollOneoff(unsafe.Pointer(&subscriptions), unsafe.Pointer(&events), 2, &ready); errno != 0 {
			return 0, syscall.Errno(errno)
		}
		for _, event := range events[:ready] {
			if event[10] == fdRead {
				if errno := binary.LittleEndian.Uint16(event[8:]); errno != 0 {
					return 0, syscall.Errno(errno)
				}
				return r.stdin.Read(buf)
			}
		}
	}
}
