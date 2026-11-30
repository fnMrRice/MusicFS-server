package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

type neteaseLinkTransport struct {
	writes   chan string
	addedAt  atomic.Int64
	repeated atomic.Bool
}

type neteaseLinkProvider struct{ *onlineplugins.Client }

func (neteaseLinkProvider) Descriptor() pluginproto.OnlineDescriptor {
	return onlineplugins.Describe(online.Netease)
}

func (p *neteaseLinkTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	switch r.URL.Path {
	case "/api/v6/playlist/detail":
		body = `{"code":200,"playlist":{"id":91,"userId":12345,"name":"Private","privacy":10,"trackCount":0,"trackIds":[]}}`
		if at := p.addedAt.Load(); at > 0 {
			body = fmt.Sprintf(`{"code":200,"playlist":{"id":91,"userId":12345,"name":"Private","privacy":10,"trackCount":1,"trackIds":[{"id":42,"at":%d}]}}`, at)
			if p.repeated.Load() {
				body = fmt.Sprintf(`{"code":200,"playlist":{"id":91,"userId":12345,"name":"Private","trackCount":3,"trackIds":[{"id":42,"at":%d},{"id":42,"at":%d},{"id":42}]}}`, at, at+1)
			}
		}
	case "/api/playlist/manipulate/tracks":
		p.addedAt.Store(1750000000000)
		p.writes <- fmt.Sprintf("%s/%s/%s", r.URL.Query().Get("op"), r.URL.Query().Get("pid"), r.URL.Query().Get("trackIds"))
		body = `{"code":200}`
	default:
		return onlineTransport{}.RoundTrip(r)
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAddingAccountTrackToLinkedPlaylist(t *testing.T) {
	server, store, _ := libraryHTTP(t)
	cookie := login(t, server)
	const instance = "7fe223d0-a3bd-5e87-87f8-305dc26d9041"
	upstream := &neteaseLinkTransport{writes: make(chan string, 3)}
	client, err := onlineplugins.New(online.Netease, online.Scope{UserID: "admin", InstanceID: instance}, onlineplugins.Options{Transport: testkit.OnlineAccountTransport(upstream)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	testkit.RestoreOnlineFixture(t, client, online.Netease, "admin", instance)
	host, err := onlinehost.New([]onlinehost.Runtime{{Owner: "admin", InstanceID: instance, Platform: online.Netease, ConfigRevision: "r1", Enabled: true, Provider: neteaseLinkProvider{client}}},
		onlinehost.WithPlaylistCache(t.TempDir()), onlinehost.WithPlaylistOrigins(store))
	if err != nil {
		t.Fatal(err)
	}
	links := playlists.NewLinks(store, host)
	server.RegisterOnline(host)
	server.RegisterPlaylistTrackSources(host, store)
	server.RegisterPlaylistLinks(links)
	server.RegisterPlaylists(playlists.NewAggregate(store))
	request := func(method, path string, value any, status int, schema string) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
		r.AddCookie(cookie)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "test-linked-playlist")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		testkit.ValidateHTTP(t, schema, w.Body.Bytes())
		return w.Body.Bytes()
	}

	playlist, err := store.CreatePlaylist(t.Context(), "admin", playlists.CreatePlaylistRequest{Name: "Local", Bindings: []playlists.PlaylistBinding{}}, "create-empty-playlist")
	if err != nil {
		t.Fatal(err)
	}
	base := "/online-instances/" + instance
	request("PUT", base+"/playlists/91/link", map[string]string{"accountId": "12345", "playlistId": playlist.ID}, 200, "OnlinePlaylistLink")
	const sources = "/playlist-track-sources"
	request("POST", base+sources, map[string]any{"accountId": "other", "externalIds": []string{"42"}}, 403, "Error")
	request("POST", base+sources, map[string]any{"accountId": "12345", "externalIds": []string{}}, 400, "Error")
	// 插件对单实例的元数据请求执行每秒一次的准入限制。
	time.Sleep(1010 * time.Millisecond)
	raw := request("POST", base+sources, map[string]any{"accountId": "12345", "externalIds": []string{"42", "42"}}, 200, "OnlinePlaylistTrackSources")
	var result struct {
		Items []playlists.RegisteredTrack
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Items) != 2 || result.Items[0] != result.Items[1] || result.Items[0].TrackID == "" || result.Items[0].SourceTrackID == "" {
		t.Fatalf("unexpected track references: %s", raw)
	}
	from := playlists.AddedFrom{Kind: "search", Query: "试听", ProviderInstanceID: instance}
	binding := playlists.PlaylistBinding{Kind: "local", Entries: []playlists.LocalEntry{{Source: playlists.SourceRef{TrackID: &result.Items[0].TrackID}, AddedFrom: &from}}}
	request("PUT", "/playlists/"+playlist.ID, playlists.EditPlaylistRequest{ExpectedRevision: playlist.RuleRevision, Name: playlist.Name, Bindings: []playlists.PlaylistBinding{binding}}, 200, "Playlist")
	raw = request("GET", "/playlist-links", nil, 200, "OnlinePlaylistLinks")
	var queued struct{ Items []playlists.PlaylistLink }
	if err := json.Unmarshal(raw, &queued); err != nil || len(queued.Items) != 1 || queued.Items[0].PendingCount != 1 {
		t.Fatalf("unexpected pending additions: %s", raw)
	}
	stop := links.Start(t.Context())
	defer stop()
	select {
	case write := <-upstream.writes:
		if write != `add/91/["42"]` {
			t.Fatalf("unexpected upstream mutation: %s", write)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("linked track did not reach the upstream playlist")
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		links, err := store.PlaylistLinks(t.Context(), "admin")
		if err != nil {
			t.Fatal(err)
		}
		if len(links) == 1 && links[0].PendingCount == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("linked track addition was not confirmed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var page online.PlaylistTracksPage
	raw = request("GET", base+"/playlists/91/tracks?limit=10", nil, 200, "OnlinePlaylistTracksPage")
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Items) != 1 || page.Items[0].AddedFrom == nil || *page.Items[0].AddedFrom != from {
		t.Fatalf("online playlist lost confirmed origin: %s", raw)
	}
	upstream.repeated.Store(true)
	if _, err := host.BrowsePlaylist(t.Context(), "admin", instance, "91", true); err != nil {
		t.Fatal(err)
	}
	page = online.PlaylistTracksPage{}
	raw = request("GET", base+"/playlists/91/tracks?limit=10", nil, 200, "OnlinePlaylistTracksPage")
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Items) != 3 || page.Items[0].AddedFrom == nil || *page.Items[0].AddedFrom != from || page.Items[1].AddedFrom != nil || page.Items[2].AddedFrom != nil {
		t.Fatalf("repeated playlist members did not retain distinct origins: %s", raw)
	}
}
