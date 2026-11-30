package webdav

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

var httpClient = &http.Client{
	Transport: func() *http.Transport {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = 30 * time.Second
		return t
	}(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type scopedClient struct{ base *url.URL }

func (c scopedClient) allowed(u *url.URL) bool {
	name := canonicalHref(u.Path)
	return u.Scheme == c.base.Scheme && strings.EqualFold(u.Host, c.base.Host) &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && path.Clean(name) == name &&
		(name == c.base.Path || strings.HasPrefix(name, strings.TrimSuffix(c.base.Path, "/")+"/"))
}

// 重定向仅允许同一集合补上末尾斜杠，保留 PROPFIND 方法和请求体。
func (c scopedClient) Do(req *http.Request) (*http.Response, error) {
	if !c.allowed(req.URL) {
		return nil, fs.ErrPermission
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		res.Body.Close()
		dest, err := res.Location()
		if err != nil || req.Method != "PROPFIND" || !c.allowed(dest) ||
			dest.EscapedPath() != req.URL.EscapedPath()+"/" || req.GetBody == nil {
			return nil, fs.ErrPermission
		}
		next := req.Clone(req.Context())
		next.URL = dest
		next.Body, err = req.GetBody()
		if err != nil {
			return nil, err
		}
		res, err = httpClient.Do(next)
		if err != nil {
			return nil, err
		}
	}
	switch {
	case req.Method == "PROPFIND" && res.StatusCode == http.StatusMultiStatus:
		// 限制多状态 XML 的内存开销，正文读取则由宿主逐块计量。
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(res.Body, 16<<20), res.Body}
	case req.Method == http.MethodGet && res.StatusCode == http.StatusOK:
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		res.Body.Close()
		return nil, fs.ErrNotExist
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized:
		res.Body.Close()
		return nil, fs.ErrPermission
	default:
		res.Body.Close()
		return nil, fmt.Errorf("unexpected WebDAV response status %d", res.StatusCode)
	}
	return res, nil
}
