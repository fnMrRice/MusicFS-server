package playback_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPlaybackWebSocketControlsKeepHTTPAudioAndRange(t *testing.T) {
	player, _, create, path := playbackService(t)
	authentication := auth.New("test-control-secret", []string{"http://localhost"})
	server := api.New(api.Options{Auth: authentication, InstanceID: "test-instance", Ready: func() bool { return true }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	server.RegisterPlayback(player)
	host := httptest.NewServer(server)
	defer func() { server.CloseControl(); server.WaitControl(); host.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cookieHeader := (&http.Cookie{Name: api.CookieName, Value: authentication.BrowserTicket()}).String()
	conn, _, err := websocket.Dial(ctx, host.URL+"/api/v1/control", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"http://localhost"}, "Cookie": []string{cookieHeader}}, Subprotocols: []string{"musicfs.control.v1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth"}); err != nil {
		t.Fatal(err)
	}
	var ready struct {
		Type string `json:"type"`
	}
	if err := wsjson.Read(ctx, conn, &ready); err != nil || ready.Type != "ready" {
		t.Fatal("missing ready", err)
	}
	call := func(id, method, route string, body any, key string, status int) json.RawMessage {
		t.Helper()
		message := map[string]any{"type": "request", "id": id, "method": method, "path": route}
		if body != nil {
			message["body"] = body
		}
		if key != "" {
			message["idempotencyKey"] = key
		}
		if err := wsjson.Write(ctx, conn, message); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Type   string          `json:"type"`
			ID     string          `json:"id"`
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		if err := wsjson.Read(ctx, conn, &result); err != nil {
			t.Fatal(err)
		}
		if result.Type != "response" || result.ID != id || result.Status != status {
			t.Fatalf("control response: %+v %s", result, result.Body)
		}
		return result.Body
	}
	created := call("create-playback", "POST", "/playback/sessions", create, "create-control-key", 201)
	testkit.ValidateHTTP(t, "Playback", created)
	var description playback.Description
	if err := json.Unmarshal(created, &description); err != nil {
		t.Fatal(err)
	}
	replay := call("replay-playback", "POST", "/playback/sessions", create, "create-control-key", 201)
	if !bytes.Equal(created, replay) {
		t.Fatal("idempotent creation changed description")
	}
	wave, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	readAudio := func(url string, status int) {
		t.Helper()
		request, _ := http.NewRequestWithContext(ctx, "GET", host.URL+url, nil)
		request.Header.Set("Cookie", cookieHeader)
		request.Header.Set("Range", "bytes=0-43")
		response, err := host.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != status {
			t.Fatal("audio response", response.StatusCode, err, string(data))
		}
		if status == 206 && (!bytes.Equal(data, wave[:44]) || response.Header.Get("Content-Range") == "") {
			t.Fatal("HTTP Range audio changed")
		}
	}
	keepalive := "/playback/sessions/" + description.SessionID + "/keepalive"
	renewed := call("keepalive-original", "POST", keepalive, nil, "", 200)
	var renewal struct{ ExpiresAt time.Time }
	if err := json.Unmarshal(renewed, &renewal); err != nil || renewal.ExpiresAt.Before(description.ExpiresAt) {
		t.Fatalf("invalid renewal: %s (%v)", renewed, err)
	}
	readAudio(description.StreamURL, 206)
	seek := map[string]any{"attemptId": description.AttemptID, "positionMs": 2000}
	call("seek-original", "POST", "/playback/sessions/"+description.SessionID+"/seek", seek, "seek-original-key", 409)
	call("stop-original", "DELETE", "/playback/sessions/"+description.SessionID, nil, "", 204)
	call("keepalive-stopped", "POST", keepalive, nil, "", 404)
	readAudio(description.StreamURL, 404)
	create.Preferences.ForceProcessing = true
	processed := call("create-processed", "POST", "/playback/sessions", create, "create-processed-key", 201)
	if err := json.Unmarshal(processed, &description); err != nil {
		t.Fatal(err)
	}
	seek["attemptId"] = description.AttemptID
	updated := call("seek-playback", "POST", "/playback/sessions/"+description.SessionID+"/seek", seek, "seek-control-key", 200)
	var next playback.Description
	if err := json.Unmarshal(updated, &next); err != nil || next.AttemptID == description.AttemptID {
		t.Fatal("seek did not replace attempt", err)
	}
	readAudio(description.StreamURL, 409)
	recovery := map[string]any{"attemptId": next.AttemptID, "positionMs": 2000, "observedError": map[string]string{"code": "MEDIA_ERROR", "message": "Synthetic media failure"}}
	recovered := call("recover-playback", "POST", "/playback/sessions/"+description.SessionID+"/recover", recovery, "recover-control-key", 200)
	if err := json.Unmarshal(recovered, &next); err != nil {
		t.Fatal(err)
	}
	call("stop-playback", "DELETE", "/playback/sessions/"+description.SessionID, nil, "", 204)
	readAudio(next.StreamURL, 404)

	// 桌面端经控制通道创建和续期。曲目分界在定位后应完整保留。
	request := continuousCueRequest(create)
	created = call("cue-create", "POST", "/playback/sessions", request, "cue-control-create", 201)
	testkit.ValidateHTTP(t, "Playback", created)
	var cue playback.Description
	if err := json.Unmarshal(created, &cue); err != nil {
		t.Fatal(err)
	}
	checkCueContinuity(t, cue, request, 4387, 0)
	route := "/playback/sessions/" + cue.SessionID
	call("cue-keepalive", "POST", route+"/keepalive", nil, "", 200)
	// 第三曲起点是 ceil((286-75)*1000/75) = 2814 ms。
	position := playback.ControlRequest{AttemptID: cue.AttemptID, PositionMs: 2814}
	updated = call("cue-seek", "POST", route+"/seek", position, "cue-control-seek", 200)
	testkit.ValidateHTTP(t, "Playback", updated)
	var third playback.Description
	if err := json.Unmarshal(updated, &third); err != nil {
		t.Fatal(err)
	}
	checkCueContinuity(t, third, request, 4387, 2814)
	call("cue-stop", "DELETE", route, nil, "", 204)
}
