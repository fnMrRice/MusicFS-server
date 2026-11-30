package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPersonalHTTPProfileFavoritesHistoryAndAuthorization(t *testing.T) {
	server, store, _ := libraryHTTP(t)
	server.RegisterPersonal(personal.New(store))
	cookie := login(t, server)
	ctx := context.Background()
	tracks := map[string]library.Track{}
	for _, owner := range []string{"admin", "other"} {
		provider := "316664dc-7106-5acd-8df7-88c9d0d9baef"
		if owner == "other" {
			provider = "843558e1-a158-56ac-834a-baffd12bb5c5"
		}
		if _, _, err := store.Enqueue(ctx, owner, provider, testkit.ScanPlan(provider), "personal-fixture"); err != nil {
			t.Fatal(err)
		}
		job, err := store.Claim(ctx)
		if err != nil {
			t.Fatal(err)
		}
		items := []library.Observation{}
		for _, name := range []string{"first", "second"} {
			items = append(items, library.Observation{Observation: pluginproto.Observation{ExternalID: name, RootID: provider, RelativePath: "secret/" + name + ".wav", DisplayName: name, ObservedVersion: "v1", SizeBytes: 100}, Artists: []string{}})
		}
		if err = store.Publish(ctx, job, testkit.ScanPublication(job, items)); err != nil {
			t.Fatal(err)
		}
		if err = store.Finish(ctx, job, len(items), nil); err != nil {
			t.Fatal(err)
		}
		page, err := store.ListTracks(ctx, owner, provider, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, track := range page.Items {
			tracks[owner+"/"+track.DisplayName] = track
		}
	}
	request := func(method, path string, body any, status int, change func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
		r.AddCookie(cookie)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if change != nil {
			change(r)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		switch {
		case status >= 400:
			testkit.ValidateHTTP(t, "Error", w.Body.Bytes())
		case status == http.StatusNoContent:
		case method == "GET":
			testkit.ValidateHTTP(t, "PersonalCollectionPage", w.Body.Bytes())
		default:
			testkit.ValidateHTTP(t, "PersonalCollectionEntry", w.Body.Bytes())
		}
		if strings.Contains(w.Body.String(), "secret/") || strings.Contains(w.Body.String(), tracks["other/first"].ID) {
			t.Fatal("personal response leaked private source")
		}
		return w
	}
	request("GET", "/me/profile", nil, 404, nil)
	first, second := tracks["admin/first"], tracks["admin/second"]
	favoritePath := "/library/favorites/" + first.ID
	created := request("PUT", favoritePath, nil, 200, nil)
	replayed := request("PUT", favoritePath, nil, 200, nil)
	if created.Body.String() != replayed.Body.String() {
		t.Fatal("favorite replay changed timestamp")
	}
	request("PUT", "/library/favorites/"+second.ID, nil, 200, nil)
	request("PUT", "/library/favorites/"+tracks["other/first"].ID, nil, 404, nil)
	request("PUT", favoritePath, map[string]any{}, 400, nil)
	var page personal.Page
	w := request("GET", "/library/favorites?limit=1", nil, 200, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.NextCursor == nil {
		t.Fatal("favorites did not paginate")
	}
	request("GET", "/library/favorites?cursor="+*page.NextCursor, nil, 200, nil)
	request("GET", "/library/recently-played?cursor="+*page.NextCursor, nil, 410, nil)
	request("DELETE", favoritePath, nil, 204, nil)
	request("GET", "/library/favorites?cursor="+*page.NextCursor, nil, 410, nil)
	request("DELETE", favoritePath, nil, 204, nil)
	request("DELETE", "/library/favorites", nil, 204, nil)
	for _, query := range []string{"limit=0", "limit=101", "limit=1&limit=2", "limit=01", "cursor=", "unknown=true"} {
		request("GET", "/library/favorites?"+query, nil, 400, nil)
	}
	for _, change := range []func(*http.Request){func(r *http.Request) { r.Header.Del("Cookie") }, func(r *http.Request) { r.Header.Del("Origin") }, func(r *http.Request) { r.Header.Set("Origin", "https://untrusted.invalid") }} {
		status := 403
		r := httptest.NewRequest("PUT", "/", nil)
		r.AddCookie(cookie)
		change(r)
		if r.Header.Get("Cookie") == "" {
			status = 401
		}
		request("PUT", favoritePath, nil, status, change)
	}
	d := playback.Description{SessionID: domain.NewID(), AttemptID: domain.NewID(), AssetID: first.AssetID, SourceTrackID: first.ID}
	raw, _ := json.Marshal(d)
	if err := store.PlaybackSave(ctx, d.SessionID, raw, "active", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	input := personal.PlaybackStarted{SourceTrackID: first.ID, PlaybackSessionID: d.SessionID, AttemptID: d.AttemptID}
	one := request("POST", "/library/recently-played", input, 200, nil)
	two := request("POST", "/library/recently-played", input, 200, nil)
	if one.Body.String() != two.Body.String() {
		t.Fatal("playback event replay changed history")
	}
	wrong := input
	wrong.AttemptID = "old-attempt"
	request("POST", "/library/recently-played", wrong, 409, nil)
	wrong = input
	wrong.SourceTrackID = second.ID
	request("POST", "/library/recently-played", wrong, 409, nil)
	wrong = input
	wrong.PlaybackSessionID = "unknown"
	request("POST", "/library/recently-played", wrong, 404, nil)
	request("DELETE", "/library/recently-played/"+first.ID, nil, 204, nil)
	w = request("GET", "/library/recently-played", nil, 200, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Items) != 0 {
		t.Fatal("history did not clear")
	}
	request("DELETE", "/library/recently-played", nil, 204, nil)
}
