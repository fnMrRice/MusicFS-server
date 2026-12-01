package extensionnet

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

const maxBody = 256 << 10

// Broker 的连接、配额和权限申请只属于一次插件调用。
type Broker struct {
	id        string
	allowed   map[string]map[string]bool
	client    *http.Client
	mu        sync.Mutex
	sockets   map[string]*socket
	requested map[string]bool
	closed    bool
	opens     int
}

func New(policy Policy, pluginID string) (*Broker, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	b := &Broker{id: pluginID, allowed: make(map[string]map[string]bool), sockets: make(map[string]*socket), requested: make(map[string]bool)}
	for _, protocol := range []string{"http", "websocket", "tcp", "udp"} {
		b.allowed[protocol] = make(map[string]bool)
		for _, target := range policy.targets(protocol) {
			key, _ := targetKey(protocol, target, true)
			b.allowed[protocol][key] = true
		}
	}
	b.client = &http.Client{
		Transport:     &http.Transport{DialContext: dialTarget, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 8 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableCompression: true, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return b, nil
}

func (b *Broker) Close() {
	b.mu.Lock()
	b.closed = true
	sockets := b.sockets
	b.sockets = make(map[string]*socket)
	b.mu.Unlock()
	for _, socket := range sockets {
		socket.close()
	}
	b.client.CloseIdleConnections()
}

func (b *Broker) Handle(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return nil, denied()
	}
	switch method {
	case "host.permissions.request":
		var q struct{ Protocol, Target string }
		if !decode(raw, &q) {
			return nil, invalid()
		}
		key, err := targetKey(q.Protocol, q.Target, true)
		if err != nil {
			return nil, invalid()
		}
		granted := b.allowed[q.Protocol][key]
		if !granted {
			b.RecordRequest(ctx, "network."+q.Protocol, key)
		}
		return map[string]bool{"granted": granted}, nil
	case "host.http.request":
		return b.httpRequest(ctx, raw)
	case "host.socket.open":
		return b.open(ctx, raw)
	case "host.socket.read", "host.socket.write", "host.socket.close":
		return b.socketOperation(ctx, method, raw)
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "Unknown extension host method")
	}
}

// RecordRequest 记录需要由管理员审核的权限，不修改运行中的授权。
func (b *Broker) RecordRequest(ctx context.Context, permission, target string) {
	key := permission + ":" + target
	b.mu.Lock()
	record := !b.closed && !b.requested[key] && len(b.requested) < 16
	if record {
		b.requested[key] = true
	}
	b.mu.Unlock()
	if record {
		slog.InfoContext(ctx, "Plugin requested permission", "pluginId", b.id, "permission", permission, "target", target)
	}
}

func (b *Broker) authorize(protocol, target string) error {
	key, err := targetKey(protocol, target, false)
	if err != nil {
		return invalid()
	}
	if !b.allowed[protocol][key] {
		return denied()
	}
	return nil
}

func decode(raw json.RawMessage, dst any) bool {
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(new(any)) == io.EOF
}

func denied() error {
	return pluginproto.Failure("ACCESS_DENIED", "Extension network access is not granted")
}
func invalid() error {
	return pluginproto.Failure("INVALID_ARGUMENT", "Invalid extension network request")
}
func failed() error {
	return pluginproto.Failure("TEMPORARY_FAILURE", "Extension network operation failed")
}
