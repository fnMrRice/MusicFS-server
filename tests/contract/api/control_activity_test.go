package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/coder/websocket"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
)

func connectControl(t *testing.T, host *httptest.Server, server *api.Server) *websocket.Conn {
	t.Helper()
	conn := dialControl(t, host, login(t, server))
	readControl(t, conn, "ready")
	return conn
}

func TestControlActivityCoalescesAndScopesChanges(t *testing.T) {
	s := api.New(api.Options{SecureCookie: true, Auth: auth.New(testToken, []string{origin})})
	host := controlHTTP(t, s, nil)
	listener := connectControl(t, host, s)
	admin := connectControl(t, host, s)
	other := connectControl(t, host, s)

	// 各设备都收到曲库变更。
	s.NotifyScan("listener", "scan-test", true)
	s.NotifyPluginJobs("other")
	s.NotifyPlaylistSync("admin")

	check := func(conn *websocket.Conn, want ...string) {
		t.Helper()
		message := readControl(t, conn, "event")
		var activity struct{ Resources []string }
		if message.Event != "activity.changed" || json.Unmarshal(message.Data, &activity) != nil || !slices.Equal(activity.Resources, want) {
			t.Fatalf("unexpected activity: %s %s, want %v", message.Event, message.Data, want)
		}
	}
	check(listener, "playlistSync", "pluginJobs", "scans")
	check(admin, "playlistSync", "pluginJobs", "scans")
	check(other, "playlistSync", "pluginJobs", "scans")
	s.NotifyPlaylistSync("listener")
	check(listener, "playlistSync")
}
