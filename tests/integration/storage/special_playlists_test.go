package storage_test

import (
	"encoding/json"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"testing"
	"time"
)

func TestRecentPlaylistSeparatesLatestPlayFromFirstAddition(t *testing.T) {
	s, _, tracks := matchingFixture(t, 2)
	ctx := t.Context()
	play := func(i int) time.Time {
		t.Helper()
		d := playback.Description{SessionID: domain.NewID(), AttemptID: domain.NewID(), AssetID: tracks[i].AssetID, SourceTrackID: tracks[i].ID}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.PlaybackSave(ctx, d.SessionID, raw, "active", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		entry, err := s.RecordPlaybackStarted(ctx, personal.PlaybackStarted{SourceTrackID: d.SourceTrackID, PlaybackSessionID: d.SessionID, AttemptID: d.AttemptID})
		if err != nil {
			t.Fatal(err)
		}
		return entry.RecordedAt
	}
	first, second := play(0), play(1)
	play(0)
	p, err := s.Playlist(ctx, domain.LibraryScope, personal.Recent)
	if err != nil {
		t.Fatal(err)
	}
	api := playlists.NewAggregate(s)
	for _, newest := range []bool{false, true} {
		page, err := api.Page(ctx, domain.LibraryScope, p.ID, p.SnapshotRevision, 0, 2, newest)
		if err != nil || len(page.Items) != 2 {
			t.Fatal(page, err)
		}
		a, b := page.Items[0], page.Items[1]
		if newest {
			a, b = b, a
		}
		if a.ID != tracks[0].ID || b.ID != tracks[1].ID || !a.AddedAt.Equal(first) || !b.AddedAt.Equal(second) {
			t.Fatalf("unexpected recent playlist order or addition times (newest=%v): %+v", newest, page.Items)
		}
	}
}

func TestSpecialPlaylistCanonicalFavoriteSourcesAndPlaybackMember(t *testing.T) {
	s, _, sources := matchingFixture(t, 3)
	ctx := t.Context()
	track, err := s.SaveMusicTrack(ctx, "admin", "", 0, music.TrackInput{TrackFields: music.TrackFields{Title: "Archive"}}, "song-without-source")
	if err != nil {
		t.Fatal(err)
	}
	favorite, err := s.PutFavorite(ctx, "admin", track.ID)
	if err != nil || favorite.Track != nil || favorite.MusicTrack.ID != track.ID {
		t.Fatal(favorite, err)
	}
	ids := []string{sources[0].ID, sources[1].ID}
	if _, err = s.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: ids, TargetRecordingID: &track.ID}, "attach-existing-sources"); err != nil {
		t.Fatal(err)
	}
	chosen := sources[1].ID
	favorite, err = s.SetFavoriteSource(ctx, "admin", track.ID, &chosen)
	if err != nil || favorite.Track == nil || favorite.Track.ID != chosen {
		t.Fatal(favorite, err)
	}
	duplicate, err := s.PutFavorite(ctx, "admin", sources[0].ID)
	if err != nil || duplicate.ForcedSourceID == nil || *duplicate.ForcedSourceID != chosen || duplicate.RecordedAt != favorite.RecordedAt {
		t.Fatal(duplicate, err)
	}
	p, err := s.Playlist(ctx, "admin", personal.Favorites)
	if err != nil || p.Kind != personal.Favorites {
		t.Fatal(p, err)
	}
	snapshot, err := s.PlaylistSnapshot(ctx, "admin", p.ID, p.SnapshotRevision)
	if err != nil || len(snapshot.Entries) != 1 || *snapshot.Entries[0].Source.TrackID != track.ID || *snapshot.Entries[0].Source.ForcedSourceID != chosen {
		t.Fatal(snapshot, err)
	}
	if _, err = s.SetFavoriteSource(ctx, "admin", track.ID, &sources[2].ID); err == nil {
		t.Fatal("unrelated favorite source accepted")
	}
	if err = s.CommitPlayback(ctx, "playback", []byte("{}"), time.Now().Add(time.Minute), "test", "member-bound-playback", "digest", track.ID, sources[2].ID); err == nil {
		t.Fatal("unrelated playback source accepted")
	}
	if _, err = s.SetFavoriteSource(ctx, "admin", track.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlaylistSnapshot(ctx, "admin", p.ID, p.SnapshotRevision); err == nil {
		t.Fatal("expired special playlist snapshot accepted")
	}
}
