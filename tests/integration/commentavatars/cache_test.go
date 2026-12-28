package commentavatars_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/commentavatars"
)

const origin = "https://p1.music.126.net/photo.png"

var hosts = []string{"*.music.126.net"}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func request(ctx context.Context, target string) *http.Request {
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	r.SetPathValue("key", path.Base(r.URL.Path))
	r.Header.Set("Authorization", "Bearer test-token")
	r.Header.Set("Cookie", "musicfs_access=test-token")
	return r
}

func wantError(t *testing.T, err error, code string) {
	t.Helper()
	var failure *domain.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestRegisterBoundsAndValidatesOrigins(t *testing.T) {
	cache := commentavatars.NewWithTransport(transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected upstream request")
		return nil, nil
	}))
	for _, raw := range []string{
		"", "https://music.126.net/a", "https://p1.music.126.net.invalid/a",
		"https://127.0.0.1/a", "https://user@p1.music.126.net/a", "https://p1.music.126.net:443/a",
		"http://p1.music.126.net/a", origin + "?token=private", origin + "?", origin + "#x",
	} {
		if target := cache.Register(raw, hosts); target != "" {
			t.Fatalf("accepted invalid origin %q", raw)
		}
	}
	target := cache.Register(origin, hosts)
	if !regexp.MustCompile("^/api/v1/comment-avatars/[0-9a-f]{64}$").MatchString(target) ||
		cache.Register(origin, []string{"p1.music.126.net"}) != target || cache.Register(origin, []string{"elsewhere.test"}) != "" {
		t.Fatalf("unexpected avatar registration: %q", target)
	}
	wantError(t, cache.Serve(httptest.NewRecorder(), request(t.Context(), target+"?url="+origin)), "INVALID_ARGUMENT")
	wantError(t, cache.Serve(httptest.NewRecorder(), request(t.Context(), "/api/v1/comment-avatars/unknown")), "NOT_FOUND")
	for i := range 1000 {
		cache.Register(fmt.Sprintf("%s/%d", origin, i), hosts)
	}
	wantError(t, cache.Serve(httptest.NewRecorder(), request(t.Context(), target)), "NOT_FOUND")
	cache.DisableRemoteFiles()
	if cache.Register(origin, hosts) != "" {
		t.Fatal("disabled HTTP file plugin accepted an avatar")
	}
}

func picture(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func response(body []byte) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}
}

func TestCommentAndAccountShareOnePrivateThumbnail(t *testing.T) {
	data := append(picture(t, 180, 140), []byte("metadata")...)
	var count atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	cache := commentavatars.NewWithTransport(transport(func(req *http.Request) (*http.Response, error) {
		if count.Add(1) == 1 {
			close(entered)
		}
		if req.URL.String() != origin || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
			t.Error("unexpected destination or credential forwarding")
		}
		<-release
		return response(data), nil
	}))
	ref := cache.Register(origin, hosts)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			recorder := httptest.NewRecorder()
			if err := cache.Serve(recorder, request(t.Context(), ref)); err != nil {
				t.Errorf("avatar delivery failed: %v", err)
				return
			}
			if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "image/png" ||
				!strings.HasPrefix(recorder.Header().Get("Cache-Control"), "private, max-age=") ||
				bytes.Contains(recorder.Body.Bytes(), []byte("metadata")) {
				t.Errorf("unexpected thumbnail response: %v", recorder.Header())
			}
			got, err := png.Decode(recorder.Body)
			if err != nil || got.Bounds().Size() != image.Pt(96, 96) {
				t.Errorf("invalid thumbnail: %v", err)
			}
		})
	}
	<-entered
	close(release)
	wg.Wait()
	r := request(t.Context(), cache.Register(origin, hosts))
	r.Method = http.MethodHead
	recorder := httptest.NewRecorder()
	if err := cache.Serve(recorder, r); err != nil || recorder.Body.Len() != 0 || count.Load() != 1 {
		t.Fatalf("expected one shared fetch, got %d: %v", count.Load(), err)
	}
}

func TestRejectInvalidImagesAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
		code string
	}{
		{"redirect", nil, "SOURCE_UNAVAILABLE"},
		{"html", []byte("<html>not an image</html>"), "UNSUPPORTED"},
		{"truncated", picture(t, 20, 20)[:40], "UNSUPPORTED"},
		{"oversized", make([]byte, 3<<20+1), "UNSUPPORTED"},
		{"dimensions", picture(t, 5000, 1), "UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			cache := commentavatars.NewWithTransport(transport(func(r *http.Request) (*http.Response, error) {
				requests++
				result := response(tc.body)
				if tc.name == "redirect" {
					result.StatusCode = http.StatusFound
					result.Header.Set("Location", "https://127.0.0.1/private")
				}
				return result, nil
			}))
			ref := cache.Register(origin, hosts)
			for range 2 {
				wantError(t, cache.Serve(httptest.NewRecorder(), request(t.Context(), ref)), tc.code)
			}
			if requests != 1 {
				t.Fatalf("expected one upstream request, got %d", requests)
			}
		})
	}
}
