package playback_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
)

func TestLocalPlaybackRangeValidation(t *testing.T) {
	player, _, request, _ := playbackService(t)
	d, err := player.Create(t.Context(), request, "local-range-validation")
	if err != nil {
		t.Fatal(err)
	}
	server := api.New(api.Options{Auth: auth.New("test-credential", []string{"http://localhost"})})
	server.RegisterPlayback(player)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, tc := range []struct {
			name   string
			header string
			status int
		}{
			{"partial", "bytes=4-8", http.StatusPartialContent},
			{"unsatisfiable", "bytes=999999999-", http.StatusRequestedRangeNotSatisfiable},
			{"malformed", "bytes=8-4", http.StatusBadRequest},
			{"excessive", "bytes=" + strings.Repeat("0-1,", 16) + "0-1", http.StatusBadRequest},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				r := httptest.NewRequest(method, d.StreamURL, nil)
				r.Header.Set("Authorization", "Bearer test-credential")
				r.Header.Set("Range", tc.header)
				w := httptest.NewRecorder()
				server.ServeHTTP(w, r)
				if w.Code != tc.status {
					t.Fatalf("got HTTP %d, want %d", w.Code, tc.status)
				}
				if w.Code == http.StatusPartialContent {
					if w.Header().Get("Content-Length") != "5" {
						t.Fatalf("wrong partial response length: %q", w.Header().Get("Content-Length"))
					}
					if method == http.MethodHead && w.Body.Len() != 0 {
						t.Fatal("HEAD returned audio data")
					}
				}
			})
		}
	}
}
