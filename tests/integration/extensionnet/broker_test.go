package extensionnet_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
)

func openBroker(t *testing.T, policy extensionnet.Policy) *extensionnet.Broker {
	t.Helper()
	b, err := extensionnet.New(policy, "test-network")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func invoke(t *testing.T, b *extensionnet.Broker, method string, params any, result any) error {
	t.Helper()
	input, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := b.Handle(ctx, method, input)
	if err != nil || result == nil {
		return err
	}
	output, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(output, result); err != nil {
		t.Fatal(err)
	}
	return nil
}

func call(t *testing.T, b *extensionnet.Broker, method string, params any, result any) {
	t.Helper()
	if err := invoke(t, b, method, params, result); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func denied(t *testing.T, b *extensionnet.Broker, method string, params any) {
	t.Helper()
	err := invoke(t, b, method, params, nil)
	if err == nil || pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
		t.Fatalf("%s: expected access denied, got %v", method, err)
	}
}

func TestPolicyTargets(t *testing.T) {
	for _, p := range []extensionnet.Policy{
		{HTTP: []string{"https://*.example.test"}},
		{HTTP: []string{"https://example.test/path"}},
		{HTTP: []string{"https://example.test", "https://EXAMPLE.TEST:443/"}},
		{WebSocket: []string{"https://example.test"}},
		{UDP: []string{"example.test"}},
		{TCP: []string{"example.test:0"}},
	} {
		if _, err := extensionnet.New(p, "test-network"); err == nil {
			t.Fatalf("invalid grant was accepted: %+v", p)
		}
	}
}

func TestExplicitRequestCannotEnlargeGrant(t *testing.T) {
	b := openBroker(t, extensionnet.Policy{HTTP: []string{"https://example.test:443"}})
	for _, tc := range []struct {
		protocol, target string
		allowed          bool
	}{
		{"http", "https://EXAMPLE.TEST/", true},
		{"http", "https://other.example.test", false},
		{"http", "http://example.test:443", false},
		{"http", "https://example.test:8443", false},
		{"tcp", "example.test:443", false},
		{"udp", "example.test:443", false},
		{"websocket", "wss://example.test", false},
	} {
		p := map[string]string{"protocol": tc.protocol, "target": tc.target}
		var reply struct{ Granted bool }
		call(t, b, "host.permissions.request", p, &reply)
		if reply.Granted != tc.allowed {
			t.Fatalf("unexpected grant for %v: %+v", p, reply)
		}
		if !tc.allowed {
			if tc.protocol == "http" {
				denied(t, b, "host.http.request", map[string]string{"method": "GET", "url": tc.target + "/path"})
			} else {
				denied(t, b, "host.socket.open", p)
			}
		}
	}
}

func TestHTTPForwardingAndRedirect(t *testing.T) {
	var redirects atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirects.Add(1) }))
	defer foreign.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, foreign.URL, http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Extension", r.Header.Get("X-Input"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(r.Method + ":" + r.URL.RequestURI() + ":" + string(body)))
	}))
	defer source.Close()
	b := openBroker(t, extensionnet.Policy{HTTP: []string{source.URL}})
	var reply struct {
		Status  int
		Headers http.Header
		Body    []byte
	}
	call(t, b, "host.http.request", map[string]any{
		"method": "POST", "url": source.URL + "/echo?q=1",
		"headers": map[string]string{"X-Input": "scoped"}, "body": []byte("payload"),
	}, &reply)
	if reply.Status != http.StatusCreated || reply.Headers.Get("X-Extension") != "scoped" || string(reply.Body) != "POST:/echo?q=1:payload" {
		t.Fatalf("unexpected forwarded response: %+v", reply)
	}
	call(t, b, "host.http.request", map[string]string{"method": "GET", "url": source.URL + "/redirect"}, &reply)
	if reply.Status != http.StatusFound || reply.Headers.Get("Location") != foreign.URL || redirects.Load() != 0 {
		t.Fatalf("unexpected redirected request: status=%d target hits=%d", reply.Status, redirects.Load())
	}
	denied(t, b, "host.http.request", map[string]string{"method": "GET", "url": foreign.URL})
	denied(t, b, "host.socket.open", map[string]string{"protocol": "tcp", "target": strings.TrimPrefix(source.URL, "http://")})
}
