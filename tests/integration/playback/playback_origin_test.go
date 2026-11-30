package playback_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestConfirmedPlaybackOriginHTTP(t *testing.T) {
	player, repo, input, _ := playbackServiceInstance(t, "10000000-0000-4000-8000-000000000001")
	server := api.New(api.Options{Auth: auth.New("synthetic-secret", []string{"http://localhost"}), Ready: func() bool { return true }})
	server.RegisterPlayback(player)
	server.RegisterPersonal(personal.New(repo.Store))
	call := func(method, path, schema string, input, result any, status int) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer synthetic-secret")
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Idempotency-Key", domain.NewID())
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		testkit.ValidateHTTP(t, schema, rec.Body.Bytes())
		if err = json.Unmarshal(rec.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	create := func(origin *library.PlaybackOrigin) playback.Description {
		t.Helper()
		input.PlaybackOrigin = origin
		var d playback.Description
		call("POST", "playback/sessions", "Playback", input, &d, 201)
		if !reflect.DeepEqual(d.PlaybackOrigin, origin) {
			t.Fatalf("session origin = %+v, want %+v", d.PlaybackOrigin, origin)
		}
		return d
	}
	confirm := func(d playback.Description) personal.Entry {
		t.Helper()
		body := personal.PlaybackStarted{SourceTrackID: d.SourceTrackID, PlaybackSessionID: d.SessionID, AttemptID: d.AttemptID}
		var item personal.Entry
		call("POST", "library/recently-played", "PersonalCollectionEntry", body, &item, 200)
		if !reflect.DeepEqual(item.PlaybackOrigin, d.PlaybackOrigin) {
			t.Fatalf("receipt origin = %+v, want %+v", item.PlaybackOrigin, d.PlaybackOrigin)
		}
		return item
	}
	list := func() []personal.Entry {
		t.Helper()
		var page personal.Page
		call("GET", "library/recently-played", "PersonalCollectionPage", nil, &page, 200)
		return page.Items
	}
	first := create(&library.PlaybackOrigin{Kind: "playlist", ID: "playlist-id", Name: "收藏的歌单", ProviderInstanceID: "netease-fixture", PlatformID: "1234"})
	if items := list(); len(items) != 0 {
		t.Fatalf("unconfirmed playback appeared: %+v", items)
	}
	firstReceipt := confirm(first)
	if items := list(); len(items) != 1 || !reflect.DeepEqual(items[0].PlaybackOrigin, first.PlaybackOrigin) {
		t.Fatalf("playlist origin missing: %+v", items)
	}
	second := create(&library.PlaybackOrigin{Kind: "search", Query: "演唱会"})
	confirm(second)
	duplicate := confirm(first)
	if !duplicate.RecordedAt.Equal(firstReceipt.RecordedAt) {
		t.Fatal("duplicate receipt changed its timestamp")
	}
	if items := list(); len(items) != 1 || !reflect.DeepEqual(items[0].PlaybackOrigin, second.PlaybackOrigin) {
		t.Fatalf("latest search origin lost: %+v", items)
	}
	confirm(create(nil))
	if items := list(); len(items) != 1 || items[0].PlaybackOrigin != nil {
		t.Fatalf("unexpected previous origin: %+v", items)
	}
	var count int
	if err := repo.DB.QueryRow("SELECT play_count FROM music_playlist_entries WHERE playlist_id='recently-played' AND entry_id=?", input.SourceTrackID).Scan(&count); err != nil || count != 3 {
		t.Fatalf("play count = %d, err = %v", count, err)
	}
}
