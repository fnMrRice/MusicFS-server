package extensionnet

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func (b *Broker) httpRequest(ctx context.Context, raw json.RawMessage) (any, error) {
	var q struct {
		Method, URL string
		Headers     map[string]string
		Body        []byte
	}
	if !decode(raw, &q) || len(q.Body) > maxBody || len(q.Headers) > 32 {
		return nil, invalid()
	}
	if err := b.authorize("http", q.URL); err != nil {
		return nil, err
	}
	switch q.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return nil, invalid()
	}
	req, err := http.NewRequestWithContext(ctx, q.Method, q.URL, bytes.NewReader(q.Body))
	if err != nil {
		return nil, invalid()
	}
	for key, value := range q.Headers {
		key = http.CanonicalHeaderKey(key)
		switch key {
		case "Host", "Connection", "Proxy", "Upgrade", "Transfer-Encoding", "Content-Length", "Trailer", "Te", "Keep-Alive":
			return nil, invalid()
		}
		if strings.HasPrefix(key, "Proxy-") || len(key) > 128 || len(value) > 8192 {
			return nil, invalid()
		}
		req.Header.Set(key, value)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, failed()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, failed()
	}
	if len(body) > maxBody {
		return nil, pluginproto.Failure("RESOURCE_EXHAUSTED", "Extension response exceeds the size limit")
	}
	return struct {
		Status  int         `json:"status"`
		Headers http.Header `json:"headers"`
		Body    []byte      `json:"body"`
	}{resp.StatusCode, resp.Header, body}, nil
}
