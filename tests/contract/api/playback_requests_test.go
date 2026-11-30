package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPlaybackRejectsMissingAndUnexpectedControlFields(t *testing.T) {
	server, _ := testServer()
	// 无效的播放选项须在调用业务服务前被拒绝。
	server.RegisterPlayback(nil)
	for _, path := range []string{"/api/v1/dsp/settings", "/api/v1/dsp/settings/global", "/api/v1/dsp/settings/validate"} {
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatalf("unexpected server effect endpoint %s: %d", path, w.Code)
		}
	}
	cookie := login(t, server)
	for _, test := range []struct {
		path string
		body string
	}{
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{},"playbackOrigin":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{},"playbackOrigin":{"kind":"unknown"}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{},"playbackOrigin":{"kind":"search","extra":true}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{},"playbackOrigin":{"kind":"search","query":"` + strings.Repeat("歌", 257) + `"}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{},"playbackOrigin":{"kind":"search","query":"a\u0000b"}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]},"preferences":{"dspExecution":"server"}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[]}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"formats":[]},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"nativeHttp":true,"formats":[]},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":false,"nativeHttp":true,"formats":[]},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":null,"nativeHttp":true,"formats":[]},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[{"mime":"audio/wav"}]},"preferences":{}}`},
		{"/api/v1/playback/sessions", `{"sourceTrackId":"track","capabilities":{"htmlAudio":true,"formats":[{"mime":"audio/wav","canPlay":"yes"}]},"preferences":{}}`},
		{"/api/v1/playback/sessions/session/seek", `{"attemptId":"attempt"}`},
		{"/api/v1/playback/sessions/session/seek", `{"attemptId":"attempt","positionMs":null}`},
		{"/api/v1/playback/sessions/session/seek", `{"attemptId":"attempt","positionMs":0,"observedError":null}`},
		{"/api/v1/playback/sessions/session/recover", `{"attemptId":"attempt","positionMs":0}`},
		{"/api/v1/playback/sessions/session/recover", `{"attemptId":"attempt","positionMs":0,"observedError":{"code":"MEDIA_ERROR"}}`},
		{"/api/v1/playback/sessions/session/recover", `{"attemptId":"attempt","positionMs":0,"observedError":{"code":"MEDIA_ERROR","message":"` + strings.Repeat("x", 1025) + `"}}`},
	} {
		r := httptest.NewRequest("POST", test.path, strings.NewReader(test.body))
		r.AddCookie(cookie)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "strict-contract-key")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("%s returned %d for %s", test.path, w.Code, test.body)
		}
		testkit.ValidateHTTP(t, "Error", w.Body.Bytes())
	}
}
