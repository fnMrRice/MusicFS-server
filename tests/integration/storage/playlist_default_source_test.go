package storage_test

import (
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func playlistQualityObservation(name, version string, bitrate, size int64) library.Observation {
	o := evidenceObservation(name, version)
	o.BitrateBps, o.SizeBytes = &bitrate, size
	return o
}

func TestPlaylistFollowsDefaultAcrossAllSources(t *testing.T) {
	s := evidenceStore(t)
	ctx := t.Context()
	tracks := publishEvidenceTracks(t, s, playlistQualityObservation("a", "v1", 128000, 9000), playlistQualityObservation("b", "v1", 256000, 8000))
	child := playlistCreate(t, s, "admin", "Selected", localBinding(tracks[0].ID))
	parent := playlistCreate(t, s, "admin", "Nested", playlists.PlaylistBinding{Kind: "playlist", TargetID: &child.ID}, localBinding(tracks[1].ID))
	beforeMerge := playlistBuild(t, s, "admin", parent)
	if len(beforeMerge.Entries) != 2 {
		t.Fatal(beforeMerge)
	}
	group, err := s.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: []string{tracks[0].ID, tracks[1].ID}}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := playlistBuild(t, s, "admin", parent)
	if len(snapshot.Entries) != 1 || len(snapshot.Entries[0].Provenance) != 2 || !snapshot.Entries[0].AddedAt.Equal(beforeMerge.CreatedAt) {
		t.Fatal(snapshot)
	}
	ref := snapshot.Entries[0].Source
	if ref.TrackID == nil || *ref.TrackID != *group.RecordingID || ref.ForcedSourceID != nil || ref.SourceTrackID != nil {
		t.Fatal(ref)
	}
	check := func(want string) {
		t.Helper()
		song, err := s.MusicTrack(ctx, "admin", *ref.TrackID)
		if err != nil || song.SelectedSource == nil || song.SelectedSource.ID != want {
			t.Fatal(song, err)
		}
	}
	check(tracks[1].ID)
	change, err := s.SetDefaultSource(ctx, "admin", matching.DefaultSourceRequest{ExpectedRevision: group.Revision, RecordingID: *ref.TrackID, SourceTrackID: &tracks[0].ID}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	check(tracks[0].ID)
	if _, err := s.SetDefaultSource(ctx, "admin", matching.DefaultSourceRequest{ExpectedRevision: change.Revision, RecordingID: *ref.TrackID}, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	check(tracks[1].ID)
	old, err := s.PlaylistSnapshot(ctx, "admin", parent.ID, snapshot.Revision)
	if err != nil || !reflect.DeepEqual(old, snapshot) {
		t.Fatal(old, err)
	}
}

func TestSingleSourceManualDefaultKeepsTrackIdentity(t *testing.T) {
	s, _, tracks := matchingFixture(t, 1)
	checkSingleSourceDefault(t, s, tracks[0].ID)
}

func TestPostgresSingleSourceManualDefault(t *testing.T) {
	s, err := storage.Open(t.Context(), "postgres", storage.Options{DataRoot: t.TempDir(), Values: testkit.PostgresOptions(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	track, err := s.PublishOnlineTrack(t.Context(), "admin", "instance", online.Track{ExternalID: "song", Title: "Song"})
	if err != nil {
		t.Fatal(err)
	}
	checkSingleSourceDefault(t, s, track.ID)
}

func checkSingleSourceDefault(t *testing.T, s storage.Backend, id string) {
	t.Helper()
	var revision int64
	for _, choice := range []*string{&id, nil} {
		result, err := s.SetDefaultSource(t.Context(), "admin", matching.DefaultSourceRequest{ExpectedRevision: revision, RecordingID: id, SourceTrackID: choice}, domain.NewID())
		if err != nil {
			t.Fatal(err)
		}
		revision = result.Revision
		song, err := s.MusicTrack(t.Context(), "admin", id)
		if err != nil || song.ID != id || song.SelectedSource == nil || !reflect.DeepEqual(song.SelectedSource.ManualSourceTrackID, choice) {
			t.Fatal(song, err)
		}
	}
}
