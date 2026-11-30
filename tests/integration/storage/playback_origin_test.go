package storage_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPostgresConfirmedPlaybackOrigin(t *testing.T) {
	ctx := t.Context()
	options := storage.Options{DataRoot: t.TempDir(), Values: testkit.PostgresOptions(t)}
	store, err := storage.Open(ctx, "postgres", options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			store.Close()
		}
	})
	source, err := store.PublishOnlineTrack(ctx, domain.LibraryScope, "netease-fixture", online.Track{ExternalID: "1234", Title: "Song"})
	if err != nil {
		t.Fatal(err)
	}
	d := playback.Description{SourceTrackID: source.ID, AssetID: source.AssetID, PlaybackOrigin: &library.PlaybackOrigin{Kind: "artist", Name: "歌手", PlatformID: "12345"}}
	record := func() {
		t.Helper()
		d.SessionID, d.AttemptID = domain.NewID(), domain.NewID()
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.PlaybackSave(ctx, d.SessionID, raw, "active", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		item, err := store.RecordPlaybackStarted(ctx, personal.PlaybackStarted{SourceTrackID: source.ID, PlaybackSessionID: d.SessionID, AttemptID: d.AttemptID})
		if err != nil || !reflect.DeepEqual(item.PlaybackOrigin, d.PlaybackOrigin) {
			t.Fatalf("recorded origin %+v, error %v", item.PlaybackOrigin, err)
		}
	}
	check := func() {
		t.Helper()
		page, err := store.PersonalCollection(ctx, domain.LibraryScope, personal.Recent, "", 10)
		if err != nil || len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0].PlaybackOrigin, d.PlaybackOrigin) {
			t.Fatalf("recent entries %+v, error %v", page.Items, err)
		}
	}
	record()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = storage.Open(ctx, "postgres", options)
	if err != nil {
		t.Fatal(err)
	}
	check()
	d.PlaybackOrigin = nil
	record()
	check()
}
