package provideronline_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestPlaylistTrackComposersReadOnlyExplicitCredits(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	peer := worker(t, transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/song/lyric" || r.URL.Query().Get("lv") != "-1" {
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		calls.Add(1)
		body := `{"code":200,"nolyric":true}`
		switch r.URL.Query().Get("id") {
		case "42":
			lyrics := "[00:00.000]作词：Lyricist\n[00:01]作曲：Composer One / Composer Two\n" +
				`{"t":1000,"c":[{"tx":"词曲 : "},{"tx":"Composer Three"}]}` + "\n[00:02]编曲：Arranger"
			raw, _ := json.Marshal(lyrics)
			body = fmt.Sprintf(`{"code":200,"lrc":{"lyric":%s}}`, raw)
		case "43":
		case "44":
			body = `{"code":503}`
		default:
			return nil, fmt.Errorf("unexpected track %s", r.URL.Query().Get("id"))
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	hello(t, peer)
	ctx := context.Background()
	const method = "provider.online.playlistTrackComposers"
	req := pluginproto.OnlinePlaylistTrackAddition{Context: scope(), PlaylistTrackAddition: online.PlaylistTrackAddition{AccountID: "12345", ExternalID: "91", TrackID: "42"}}
	assertCode(t, peer.Call(ctx, method, req, nil), "PLATFORM_AUTH_REQUIRED")
	authenticate(t, peer)
	req.AccountID = "67890"
	assertCode(t, peer.Call(ctx, method, req, nil), "ACCESS_DENIED")
	req.AccountID = "12345"
	var result pluginproto.OnlineResult[online.TrackComposerCredits]
	if err := peer.Call(ctx, method, req, &result); err != nil || result.Value.Validate("42") != nil || !slices.Equal(result.Value.Composers, []string{"Composer One", "Composer Two", "Composer Three"}) {
		t.Fatalf("unexpected composers: %+v %v", result.Value, err)
	}
	req.TrackID = "43"
	if err := peer.Call(ctx, method, req, &result); err != nil || result.Value.Validate("43") != nil || len(result.Value.Composers) != 0 {
		t.Fatalf("unexpected instrumental credits: %+v %v", result.Value, err)
	}
	req.TrackID = "44"
	assertCode(t, peer.Call(ctx, method, req, nil), "RATE_LIMITED")
	if calls.Load() != 3 {
		t.Fatalf("expected three lyric reads, got %d", calls.Load())
	}
}
