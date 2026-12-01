package extensionnet_test

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
)

func tcpEcho(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	disconnected := make(chan struct{})
	go func() {
		defer close(disconnected)
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}
	}()
	return listener.Addr().String(), disconnected
}

func udpEcho(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		var data [1024]byte
		for {
			n, peer, err := conn.ReadFrom(data[:])
			if err != nil {
				return
			}
			_, _ = conn.WriteTo(data[:n], peer)
		}
	}()
	return conn.LocalAddr().String()
}

func wsEcho(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/echo" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			kind, data, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http")
}

func TestSocketRoundTrips(t *testing.T) {
	tcp, closed := tcpEcho(t)
	udp, ws := udpEcho(t), wsEcho(t)
	for _, tc := range []struct {
		protocol, target string
		policy           extensionnet.Policy
	}{
		{"tcp", tcp, extensionnet.Policy{TCP: []string{tcp}}},
		{"udp", udp, extensionnet.Policy{UDP: []string{udp}}},
		{"websocket", ws + "/echo", extensionnet.Policy{WebSocket: []string{ws}}},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			b := openBroker(t, tc.policy)
			p := map[string]string{"protocol": tc.protocol, "target": tc.target}
			var opened struct{ Handle string }
			call(t, b, "host.socket.open", p, &opened)
			if opened.Handle == "" {
				t.Fatal("empty socket handle")
			}
			handle := map[string]string{"handle": opened.Handle}
			other := openBroker(t, tc.policy)
			denied(t, other, "host.socket.read", handle)
			messages := [][]byte{{0, 255, 4}}
			if tc.protocol == "websocket" {
				messages = append(messages, []byte("text frame"))
			}
			for i, message := range messages {
				wantText := i == 1
				var sent struct{ Count int }
				call(t, b, "host.socket.write", map[string]any{"handle": opened.Handle, "data": message, "text": wantText}, &sent)
				if sent.Count != len(message) {
					t.Fatalf("partial message: %d", sent.Count)
				}
				var received []byte
				for len(received) < len(message) {
					var reply struct {
						Data      []byte
						EOF, Text bool
					}
					call(t, b, "host.socket.read", handle, &reply)
					if len(reply.Data) == 0 || reply.EOF || reply.Text != wantText {
						t.Fatalf("unexpected socket reply: %+v", reply)
					}
					received = append(received, reply.Data...)
				}
				if !bytes.Equal(received, message) {
					t.Fatalf("incorrect echo: %x", received)
				}
			}
			call(t, b, "host.socket.close", handle, nil)
			denied(t, b, "host.socket.write", handle)
			b.Close()
			denied(t, b, "host.socket.open", p)
		})
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("server still owns an open TCP connection")
	}
}

func TestBrokerShutdownClosesLiveSocket(t *testing.T) {
	addr, closed := tcpEcho(t)
	b := openBroker(t, extensionnet.Policy{TCP: []string{addr}})
	params := map[string]string{"protocol": "tcp", "target": addr}
	call(t, b, "host.socket.open", params, nil)
	b.Close()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("TCP connection survived the invocation")
	}
	denied(t, b, "host.socket.open", params)
}
