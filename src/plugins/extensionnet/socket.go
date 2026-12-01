package extensionnet

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

const maxSocketBlock = 65536

type socket struct {
	conn             net.Conn
	ws               *websocket.Conn
	reading, writing atomic.Bool
}

func (s *socket) close() {
	if s.ws != nil {
		s.ws.CloseNow()
	} else {
		s.conn.Close()
	}
}

func (b *Broker) open(ctx context.Context, raw json.RawMessage) (any, error) {
	var q struct{ Protocol, Target string }
	if !decode(raw, &q) || (q.Protocol != "tcp" && q.Protocol != "udp" && q.Protocol != "websocket") {
		return nil, invalid()
	}
	if err := b.authorize(q.Protocol, q.Target); err != nil {
		return nil, err
	}
	b.mu.Lock()
	if b.closed || len(b.sockets)+b.opens >= 4 {
		b.mu.Unlock()
		return nil, pluginproto.Failure("RATE_LIMITED", "Too many active extension connections")
	}
	b.opens++
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.opens--
		b.mu.Unlock()
	}()

	s := new(socket)
	var err error
	if q.Protocol == "websocket" {
		s.ws, _, err = websocket.Dial(ctx, q.Target, &websocket.DialOptions{HTTPClient: b.client})
		if err == nil {
			s.ws.SetReadLimit(maxSocketBlock)
		}
	} else {
		s.conn, err = dialTarget(ctx, q.Protocol, q.Target)
	}
	if err != nil {
		return nil, failed()
	}
	handle := rand.Text()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || ctx.Err() != nil {
		s.close()
		return nil, denied()
	}
	b.sockets[handle] = s
	return map[string]string{"handle": handle}, nil
}

func (b *Broker) socketOperation(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var q struct {
		Handle string
		Data   []byte
		Text   bool
	}
	if !decode(raw, &q) || q.Handle == "" || len(q.Data) > maxSocketBlock {
		return nil, invalid()
	}
	b.mu.Lock()
	s := b.sockets[q.Handle]
	if method == "host.socket.close" {
		delete(b.sockets, q.Handle)
	}
	b.mu.Unlock()
	if s == nil {
		return nil, denied()
	}
	switch method {
	case "host.socket.close":
		s.close()
		return struct{}{}, nil
	case "host.socket.read":
		return s.read(ctx)
	default:
		return s.write(ctx, q.Data, q.Text)
	}
}

func (s *socket) read(ctx context.Context) (any, error) {
	if !s.reading.CompareAndSwap(false, true) {
		return nil, pluginproto.Failure("RATE_LIMITED", "A read is already active")
	}
	defer s.reading.Store(false)
	var data []byte
	var err error
	var eof, text bool
	if s.ws != nil {
		var kind websocket.MessageType
		kind, data, err = s.ws.Read(ctx)
		text = kind == websocket.MessageText
		eof = websocket.CloseStatus(err) == websocket.StatusNormalClosure
	} else {
		done := deadline(ctx, s.conn.SetReadDeadline)
		defer done()
		data = make([]byte, maxSocketBlock)
		var n int
		n, err = s.conn.Read(data)
		data = data[:n]
		eof = err == io.EOF
	}
	if err != nil && !eof {
		return nil, failed()
	}
	return struct {
		Data []byte `json:"data"`
		Text bool   `json:"text"`
		EOF  bool   `json:"eof"`
	}{data, text, eof}, nil
}

func (s *socket) write(ctx context.Context, data []byte, text bool) (any, error) {
	if text && (s.ws == nil || !utf8.Valid(data)) {
		return nil, invalid()
	}
	if !s.writing.CompareAndSwap(false, true) {
		return nil, pluginproto.Failure("RATE_LIMITED", "A write is already active")
	}
	defer s.writing.Store(false)
	var err error
	n := len(data)
	if s.ws != nil {
		kind := websocket.MessageBinary
		if text {
			kind = websocket.MessageText
		}
		err = s.ws.Write(ctx, kind, data)
	} else {
		done := deadline(ctx, s.conn.SetWriteDeadline)
		defer done()
		n, err = s.conn.Write(data)
	}
	if err != nil {
		return nil, failed()
	}
	return map[string]int{"count": n}, nil
}

// 取消单次读写时唤醒阻塞调用，恢复前等待取消回调结束。
func deadline(ctx context.Context, set func(time.Time) error) func() {
	end, _ := ctx.Deadline()
	set(end)
	applied := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		set(time.Now())
		close(applied)
	})
	return func() {
		if !stop() {
			<-applied
		}
		set(time.Time{})
	}
}
