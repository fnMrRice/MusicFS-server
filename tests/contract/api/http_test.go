package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/core/version"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const origin = "http://127.0.0.1:8080"
const testToken = "test-credential-not-for-production"

func testServer() (*api.Server, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	a := auth.New(testToken, []string{origin})
	return api.New(api.Options{Auth: a, InstanceID: "test-instance", SecureCookie: true,
		Logger: slog.New(slog.NewJSONHandler(logs, nil))}), logs
}

func login(t *testing.T, server *api.Server) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("login returned %d: %s", w.Code, w.Body.String())
	}
	testkit.ValidateHTTP(t, "AuthStatus", w.Body.Bytes())
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != api.CookieName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/api/v1" {
		t.Fatal("invalid session cookie attributes")
	}
	return cookies[0]
}

func TestTokenAndBrowserAccess(t *testing.T) {
	server, _ := testServer()
	cookie := login(t, server)
	server.Handle("PUT /api/v1/test-action", true, true, func(w http.ResponseWriter, r *http.Request) error { w.WriteHeader(204); return nil })
	for _, tc := range []struct {
		method, path, header, origin string
		cookie                       bool
		want                         int
	}{
		{"GET", "/auth/status", "", "", false, 401}, {"GET", "/auth/status", "Bearer " + testToken, "", false, 200},
		{"GET", "/auth/status", "", "", true, 200}, {"GET", "/auth/status", "Bearer invalid", "", true, 401},
		{"PUT", "/test-action", "Bearer " + testToken, "", false, 204}, {"PUT", "/test-action", "", origin, true, 204},
		{"PUT", "/test-action", "", "", true, 403}, {"PUT", "/test-action", "", "https://untrusted.invalid", true, 403},
		{"DELETE", "/auth/status", "", origin, true, 204}, {"POST", "/auth/session", "Bearer " + testToken, "", false, 404},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1"+tc.path, nil)
		if tc.header != "" {
			r.Header.Set("Authorization", tc.header)
		}
		if tc.cookie {
			r.AddCookie(cookie)
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
		if tc.method == "DELETE" && (len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge != -1) {
			t.Fatal("browser cookie was not cleared")
		}
	}
}
func TestLoginOriginAndRateLimit(t *testing.T) {
	server, _ := testServer()
	for i := 0; i < 7; i++ {
		r := httptest.NewRequest("GET", "/api/v1/auth/status", nil)
		r.Header.Set("Authorization", "Bearer invalid-credential")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if i < 5 && w.Code != 401 || i >= 5 && w.Code != 429 {
			t.Fatalf("attempt %d returned %d", i, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/api/v1/auth/status", nil)
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Origin", "https://untrusted.invalid")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin login was accepted")
	}
}

func TestHTTPDecodeAndRedaction(t *testing.T) {
	server, logs := testServer()
	server.Handle("POST /api/v1/test", false, false, func(w http.ResponseWriter, r *http.Request) error {
		var request struct {
			Name string `json:"name"`
		}
		return api.DecodeJSON(w, r, &request)
	})
	for _, body := range []string{"{", "null", `{"private":"secret"}`, `{} {}`, `{"name":"` + strings.Repeat("x", api.MaxRequestBytes) + `"}`} {
		r := httptest.NewRequest("POST", "/api/v1/test", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("invalid JSON returned %d", w.Code)
		}
		testkit.ValidateHTTP(t, "Error", w.Body.Bytes())
	}
	server.Handle("GET /api/v1/failure", false, false, func(http.ResponseWriter, *http.Request) error {
		return errors.New("private C:\\secret\\song.wav token=private-token")
	})
	r := httptest.NewRequest("GET", "/api/v1/failure?token=private-query", nil)
	r.Header.Set("X-Request-ID", "safe-request-1")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != 500 || w.Header().Get("X-Request-ID") != "safe-request-1" {
		t.Fatal("incorrect error mapping or request ID")
	}
	if strings.Contains(w.Body.String()+logs.String(), "private") || strings.Contains(logs.String(), testToken) {
		t.Fatal("sensitive error detail appeared in response or logs")
	}
	testkit.ValidateHTTP(t, "Error", w.Body.Bytes())
}

func TestHealthPanicAndStreamFailure(t *testing.T) {
	server, _ := testServer()
	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/health/ready", nil))
	testkit.ValidateHTTP(t, "Health", w.Body.Bytes())
	var health struct {
		ServerVersion string `json:"serverVersion"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || health.ServerVersion != version.Server {
		t.Fatalf("invalid server version in health response: %s", w.Body)
	}
	server.Handle("GET /api/v1/panic", false, false, func(http.ResponseWriter, *http.Request) error {
		panic("private panic details")
	})
	w = httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/panic", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "private") {
		t.Fatal("panic was not contained")
	}
	cookie := login(t, server)
	server.HandleStream("GET /api/v1/stream", func(w http.ResponseWriter, r *http.Request) error {
		if _, deadline := r.Context().Deadline(); deadline {
			t.Error("stream inherited control deadline")
		}
		_, _ = w.Write([]byte("AUDIO"))
		return domain.Fail("TEMPORARY_FAILURE", "Stream interrupted")
	})
	w = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/stream", nil)
	r.AddCookie(cookie)
	defer func() {
		if recover() != http.ErrAbortHandler || w.Body.String() != "AUDIO" {
			t.Fatal("stream error must abort without appending JSON")
		}
	}()
	server.ServeHTTP(w, r)
}
