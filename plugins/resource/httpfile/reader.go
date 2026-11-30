// Package httpfile 提供受授权的 HTTP(S) 文件读取。
package httpfile

import (
	"context"
	"net/http"
	"net/url"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
)

// Reader 打开临时文件地址。可信装配提供授权规则和公开请求头，每次打开和跳转都重新授权。
type Reader struct {
	Transport                  http.RoundTripper
	Authorize                  func(context.Context, string) (string, error)
	Accept, Referer, UserAgent string
}

func accessDenied() error {
	return fault.Fail("ACCESS_DENIED", "HTTP resource destination is not allowed")
}

func (r Reader) Open(ctx context.Context, address string) (*http.Response, error) {
	if r.Authorize == nil {
		return nil, accessDenied()
	}
	transport := r.Transport
	if transport == nil {
		transport = publicTransport
	}
	for range 4 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		target, err := r.Authorize(ctx, address)
		if err != nil {
			return nil, err
		}
		u, err := url.Parse(target)
		if err != nil || len(target) > 8192 || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
			return nil, accessDenied()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, accessDenied()
		}
		if r.Accept != "" {
			req.Header.Set("Accept", r.Accept)
		}
		if r.Referer != "" {
			req.Header.Set("Referer", r.Referer)
		}
		if r.UserAgent != "" {
			req.Header.Set("User-Agent", r.UserAgent)
		}
		res, err := sendFileRequest(req, transport)
		if err != nil {
			return nil, err
		}
		switch res.StatusCode {
		case 301, 302, 303, 307, 308:
			res.Body.Close()
			next, err := res.Location()
			if err != nil {
				return nil, accessDenied()
			}
			address = next.String()
		default:
			return res, nil
		}
	}
	return nil, accessDenied()
}

// 读取插件统一按原始字节传输，不继承 CookieJar、自动跳转或输出含签名的 URL 错误。
func sendFileRequest(req *http.Request, transport http.RoundTripper) (*http.Response, error) {
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return nil, fault.Fail("TEMPORARY_FAILURE", "HTTP resource request failed")
	}
	if res.Request == nil {
		res.Request = req
	}
	return res, nil
}
