package storage_test

import (
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
)

func TestIgnoredSourceActions(t *testing.T) {
	store, _, sources := matchingFixture(t, 2)
	ctx := t.Context()
	ignored, visible := sources[0].ID, sources[1].ID
	group, err := store.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: []string{ignored, visible}}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMusicSourceIgnored(ctx, "admin", ignored, true, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	recording := *group.RecordingID
	for _, trackID := range []string{"", recording} {
		err := store.CommitPlayback(ctx, domain.NewID(), []byte("{}"), time.Now().Add(time.Hour),
			"playback/create", domain.NewID(), "digest", trackID, ignored)
		matchingError(t, err, "CONFLICT")
	}
	_, err = store.SetDefaultSource(ctx, "admin", matching.DefaultSourceRequest{ExpectedRevision: group.Revision, RecordingID: recording, SourceTrackID: &ignored}, domain.NewID())
	matchingError(t, err, "NOT_FOUND")
	_, err = store.PutFavorite(ctx, "admin", ignored)
	matchingError(t, err, "NOT_FOUND")
	newPlaylist := func(ref playlists.SourceRef) error {
		_, err := store.CreatePlaylist(ctx, "admin", playlists.CreatePlaylistRequest{Name: "List", Bindings: []playlists.PlaylistBinding{
			{Kind: "local", Entries: []playlists.LocalEntry{{Source: ref}}},
		}}, domain.NewID())
		return err
	}
	matchingError(t, newPlaylist(playlists.SourceRef{SourceTrackID: &ignored}), "NOT_FOUND")
	if err := newPlaylist(playlists.SourceRef{TrackID: &recording}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMusicSourceIgnored(ctx, "admin", visible, true, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	matchingError(t, newPlaylist(playlists.SourceRef{TrackID: &recording}), "NOT_FOUND")
	if err := store.SetMusicSourceIgnored(ctx, "admin", ignored, false, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutFavorite(ctx, "admin", ignored); err != nil {
		t.Fatal(err)
	}
}
