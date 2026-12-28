package directory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sync"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/directoryidentity"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginlog"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

type worker struct {
	manifest   pluginproto.Manifest
	peer       *pluginproto.Peer
	mu         sync.Mutex
	identityMu sync.Mutex
	ready      bool
	instance   string
}

// Run 只接受插件入口传入的声明。宿主在握手时独立核对其可信注册信息。
func Run(ctx context.Context, input io.ReadCloser, output io.WriteCloser, identity *pluginproto.PluginIdentity, config *pluginproto.Configuration) error {
	if identity == nil || config == nil || !slices.Contains(identity.Types, pluginproto.TypeMusicSource) {
		return fmt.Errorf("PROTOCOL_MISMATCH: directory provider declaration required")
	}
	manifest := pluginproto.Manifest{
		Plugin: identity, PluginVersion: bundledplugin.Version(identity.ID), ProtocolVersion: pluginproto.ProtocolVersion,
		SourceType: pluginproto.SourceLocal, Roles: []string{"provider"},
		Capabilities:  []string{"library.scan", "metadata.read", "stream.resolve", "track.details", "library.packages", directoryidentity.Capability},
		Configuration: config, Systems: []string{runtime.GOOS}, Architectures: []string{runtime.GOARCH},
		MaxMessageBytes: pluginproto.MaxMessageBytes, MaxPageItems: pluginproto.MaxPageItems,
	}
	if err := manifest.Validate(identity.ID, "provider"); err != nil {
		return err
	}
	w := &worker{manifest: manifest}
	w.peer = pluginproto.NewPeer(ctx, input, output, "w-", w.handle)
	w.peer.Wait()
	return w.peer.Err()
}

func (w *worker) handle(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method == "host.hello" {
		w.mu.Lock()
		defer w.mu.Unlock()
		var hello pluginproto.Hello
		if json.Unmarshal(raw, &hello) != nil || hello.ProtocolVersion != pluginproto.ProtocolVersion || !instanceid.Valid(hello.InstanceID) || hello.TaskID != "" || hello.Nonce == "" || w.ready {
			return nil, fmt.Errorf("PROTOCOL_MISMATCH: invalid handshake")
		}
		w.ready = true
		w.instance = hello.InstanceID
		return pluginproto.Ready{InstanceID: hello.InstanceID, Nonce: hello.Nonce, Manifest: w.manifest}, nil
	}
	w.mu.Lock()
	ready := w.ready
	ctx = pluginlog.Context(ctx, w.manifest.Plugin.ID, w.instance)
	w.mu.Unlock()
	if !ready {
		return nil, fmt.Errorf("PROTOCOL_MISMATCH: handshake required")
	}
	switch method {
	case "provider.observePackage":
		var request pluginproto.PackageObserveRequest
		if err := pluginproto.DecodeOnline(raw, &request); err != nil {
			return nil, err
		}
		return w.observePackage(ctx, request)
	case "plugin.displayCount":
		return w.displayCount(raw)
	case "provider.scan":
		var r pluginproto.ScanRequest
		if json.Unmarshal(raw, &r) != nil {
			return nil, fmt.Errorf("ACCESS_DENIED: invalid request")
		}
		return w.scan(ctx, r)
	case "provider.trackDetails":
		var r pluginproto.ResolveRequest
		if err := pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		return w.trackDetails(ctx, r)
	case "provider.resolve", "provider.metadata":
		var r pluginproto.ResolveRequest
		if json.Unmarshal(raw, &r) != nil {
			return nil, fmt.Errorf("ACCESS_DENIED: invalid request")
		}
		return w.resolve(ctx, r, method == "provider.metadata")
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "unknown provider method")
	}
}
