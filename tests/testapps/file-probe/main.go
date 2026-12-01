// file-probe 经 WASI 的正式握手和 RPC 通道调用宿主的文件服务。
package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/fileprobe"
)

func main() {
	var peer *pluginproto.Peer
	peer = pluginproto.NewPeer(context.Background(), os.Stdin, os.Stdout, "w-", func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case "host.hello":
			var h pluginproto.Hello
			if err := json.Unmarshal(raw, &h); err != nil {
				return nil, err
			}
			m := pluginproto.Manifest{PluginID: fileprobe.ID, Plugin: fileprobe.Identity(), PluginVersion: "0.1.0", ProtocolVersion: pluginproto.ProtocolVersion, SourceType: "local", Roles: []string{"provider"}, Systems: []string{"wasip1"}, Architectures: []string{"wasm"}, MaxMessageBytes: pluginproto.MaxMessageBytes, MaxPageItems: pluginproto.MaxPageItems}
			return pluginproto.Ready{Manifest: m, Nonce: h.Nonce, InstanceID: h.InstanceID}, nil
		case "provider.resolve":
			var q pluginproto.ResolveRequest
			if err := json.Unmarshal(raw, &q); err != nil {
				return nil, err
			}
			var v json.RawMessage
			err := peer.Call(ctx, q.ExternalID, json.RawMessage(q.ExpectedVersion), &v)
			return pluginproto.Resource{ResourceRef: string(v)}, err
		default:
			return nil, pluginproto.Failure("UNSUPPORTED", "Unknown probe operation")
		}
	})
	peer.Wait()
}
