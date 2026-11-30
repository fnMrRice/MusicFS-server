package plugins_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestAccountPlaylistsWireContract(t *testing.T) {
	scope := pluginproto.Context{InstanceID: "1463118e-e2d1-564a-ab70-05a357c1b9bf", UserID: "owner", TaskID: strings.Repeat("a", 48), TimeoutMs: 10000}
	request := pluginproto.OnlinePlaylists{Context: scope, PlaylistsRequest: online.PlaylistsRequest{Limit: 20}}
	onlineContract(t, "Playlists", request)
	onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-1", "method": "provider.online.playlists", "params": request})
	page := online.PlaylistsPage{Items: []online.Playlist{{ExternalID: "91", Title: "Account playlist", SourceURL: "https://music.163.com/playlist?id=91", Writable: true}}, Consistency: online.Unversioned, ObservedAt: time.Now().UTC()}
	onlineContract(t, "PlaylistsPage", page)
	onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-2", "result": pluginproto.OnlineResult[online.PlaylistsPage]{Context: scope, Value: page}})
	addition := pluginproto.OnlinePlaylistTrackAddition{Context: scope, PlaylistTrackAddition: online.PlaylistTrackAddition{AccountID: "12345", ExternalID: "91", TrackID: "42"}}
	onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-3", "method": "provider.online.addPlaylistTrack", "params": addition})
	onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-3", "result": pluginproto.OnlineResult[bool]{Context: scope, Value: true}})
	encoded, _ := json.Marshal(request)
	value := testkit.DecodeJSON(t, encoded).(map[string]any)
	value["userId"] = "another-account"
	if onlineSchema(t, "Playlists").Validate(value) == nil {
		t.Fatal("caller-selected playlist account accepted by schema")
	}
}

func TestPlaylistTrackComposersWireContract(t *testing.T) {
	scope := pluginproto.Context{InstanceID: "1463118e-e2d1-564a-ab70-05a357c1b9bf", UserID: "owner", TaskID: strings.Repeat("a", 48), TimeoutMs: 10000}
	request := pluginproto.OnlinePlaylistTrackAddition{Context: scope, PlaylistTrackAddition: online.PlaylistTrackAddition{AccountID: "12345", ExternalID: "91", TrackID: "42"}}
	onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-1", "method": "provider.online.playlistTrackComposers", "params": request})
	for _, names := range [][]string{{}, {"First", "Second"}} {
		credits := online.TrackComposerCredits{TrackID: "42", Composers: names}
		onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-1", "result": pluginproto.OnlineResult[online.TrackComposerCredits]{Context: scope, Value: credits}})
	}
	schema := onlineSchema(t, "")
	for _, bad := range []map[string]any{
		{"trackId": "42"}, {"composers": []string{}}, {"trackId": "42", "composers": nil},
		{"trackId": "42", "composers": []string{""}}, {"trackId": "42", "artists": []string{"Performer"}},
	} {
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "h-1", "result": pluginproto.OnlineResult[map[string]any]{Context: scope, Value: bad}})
		if err != nil || schema.Validate(testkit.DecodeJSON(t, body)) == nil {
			t.Fatalf("invalid credit response accepted: %v (%v)", bad, err)
		}
	}
}

func TestPlaylistVersionMetadataContracts(t *testing.T) {
	track := online.Track{ExternalID: "42", Title: "Song", Artists: []string{"Performer"}, Album: "Album",
		SourceURL: "https://music.163.com/song?id=42", PlaybackAvailability: "unknown"}
	track.Composers = []string{"First", "Second"}
	track.AlbumNames = []string{"Album", "Compilation"}
	track.MetadataDigest = online.TrackDigest(track)
	onlineContract(t, "Track", track)
	body, err := json.Marshal(track)
	if err != nil {
		t.Fatal(err)
	}
	testkit.ValidateHTTP(t, "OnlineTrack", body)
	fields := testkit.DecodeJSON(t, body).(map[string]any)
	for _, name := range []string{"composers", "albumNames"} {
		field := testkit.ContractSchema(t, "http", "SourceTrack/properties/"+name)
		if err := field.Validate(fields[name]); err != nil || field.Validate("unstructured text") == nil {
			t.Fatalf("unexpected source track contract for %s: %v", name, err)
		}
	}
}
