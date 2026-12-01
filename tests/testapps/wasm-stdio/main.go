// wasm-stdio 由集成测试交叉编译，检查 WASI 客体实际可见的系统资源。
package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func main() {
	var probe struct{ File, Address string }
	if err := json.NewDecoder(os.Stdin).Decode(&probe); err != nil {
		return
	}
	_, fileErr := os.ReadFile(probe.File)
	conn, netErr := net.DialTimeout("tcp", probe.Address, time.Second)
	if conn != nil {
		_ = conn.Close()
	}
	_ = json.NewEncoder(os.Stdout).Encode(struct{ File, Network, Environment bool }{
		File: fileErr == nil, Network: netErr == nil, Environment: len(os.Environ()) > 0,
	})
	var command string
	if json.NewDecoder(os.Stdin).Decode(&command) != nil {
		return
	}
	switch command {
	case "spin":
		_, _ = os.Stdout.Write([]byte("!"))
		for {
		}
	case "blocked-write":
		_, _ = os.Stdout.Write([]byte("!pending"))
	case "peer":
		var peer *pluginproto.Peer
		peer = pluginproto.NewPeer(context.Background(), os.Stdin, os.Stdout, "w-", func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
			time.Sleep(5 * time.Millisecond)
			var value string
			err := peer.Call(ctx, "host.state.get", struct{}{}, &value)
			return value, err
		})
		peer.Wait()
	}
}
