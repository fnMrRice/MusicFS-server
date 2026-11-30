package storage_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func remoteBinding() playlists.Binding {
	return playlists.Binding{RemoteRef: playlists.RemoteRef{InstanceID: "netease", ExternalID: "123"}, Platform: "netease", ConfigRevision: "config-v1"}
}
func remoteImport(t *testing.T, s *sqlite.Store, owner string, b playlists.Binding) playlists.RemotePlaylist {
	t.Helper()
	p, _, err := s.ImportRemotePlaylist(context.Background(), owner, b, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func remoteClaim(t *testing.T, s *sqlite.Store, p playlists.RemotePlaylist) playlists.SyncJob {
	t.Helper()
	b := playlists.Binding{RemoteRef: p.RemoteRef, Platform: p.Platform, ConfigRevision: p.ConfigRevision}
	_, _, err := s.QueueRemoteSync(context.Background(), p.Owner, p.ID, p.BindingRevision, b, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.ClaimRemoteSync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func remoteObservation(at int64, ids ...string) playlists.Observation {
	count := int64(len(ids))
	o := playlists.Observation{PlaylistObservation: online.PlaylistObservation{Playlist: online.Playlist{ExternalID: "123", Title: "Actual title", TrackCount: &count, SourceURL: "https://music.163.com/playlist?id=123"}, Complete: true, Consistency: online.Unversioned, ObservedAt: time.Unix(at, 0).UTC(), Entries: []online.PlaylistEntry{}}}
	seen := map[string]bool{}
	for i, id := range ids {
		if !seen[id] {
			seen[id] = true
			o.Tracks = append(o.Tracks, online.TrackLookup{ExternalID: id, Track: &online.Track{ExternalID: id, Title: "Track " + id}})
		}
		o.Entries = append(o.Entries, online.PlaylistEntry{Position: i, ExternalTrackID: id})
	}
	return o
}
func remotePublish(t *testing.T, s *sqlite.Store, p playlists.RemotePlaylist, o playlists.Observation) playlists.Snapshot {
	t.Helper()
	j := remoteClaim(t, s, p)
	snapshot, err := s.FinishRemoteSync(context.Background(), j, o)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestRemotePlaylistConservativeRemovalAndImmutablePages(t *testing.T) {
	s := evidenceStore(t)
	ctx := context.Background()
	p := remoteImport(t, s, "owner", remoteBinding())
	first := remotePublish(t, s, p, remoteObservation(1000, "a", "a", "b"))
	if len(first.Entries) != 3 || first.Entries[0].ID == first.Entries[1].ID || first.Entries[0].Source.ID != first.Entries[1].Source.ID {
		t.Fatal("duplicates were collapsed")
	}
	second := remotePublish(t, s, p, remoteObservation(1001, "b", "a"))
	if len(second.Entries) != 3 || second.Entries[0].ID != first.Entries[2].ID || second.Entries[1].ID != first.Entries[0].ID || second.Entries[2].State != "suspectedRemoved" || len(second.Removals) != 0 {
		t.Fatal("first absence deleted or reordered contributions")
	}
	job := remoteClaim(t, s, p)
	incomplete := remoteObservation(1002, "b")
	incomplete.Complete = false
	_, err := s.FinishRemoteSync(ctx, job, incomplete)
	matchingError(t, err, "TEMPORARY_FAILURE")
	if err = s.FailRemoteSync(ctx, job, &domain.Error{Code: "AUTH_EXPIRED", Message: "cookie=secret"}); err != nil {
		t.Fatal(err)
	}
	afterFailure, err := s.RemotePlaylist(ctx, "owner", p.ID)
	if err != nil || afterFailure.Revision != 2 || !afterFailure.Stale || afterFailure.LastSuccessAt == nil || afterFailure.Error.Message == "cookie=secret" {
		t.Fatal("failure changed snapshot or exposed transport detail", err)
	}
	third := remotePublish(t, s, p, remoteObservation(1003, "b", "a"))
	if len(third.Entries) != 2 || len(third.Removals) != 1 || third.Removals[0].EntryID != first.Entries[1].ID || third.Removals[0].FirstMissingObservation != second.ObservationID || third.Removals[0].ConfirmedObservation != third.ObservationID {
		t.Fatal("later independent observation did not confirm occurrence removal")
	}
	old, err := s.RemoteSnapshot(ctx, "owner", p.ID, 1)
	if err != nil || !reflect.DeepEqual(first, old) {
		t.Fatal("old snapshot was mutated", err)
	}
	page, err := playlists.Page(old, 1, 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != first.Entries[1].ID || page.NextOffset == nil || *page.NextOffset != 2 {
		t.Fatal("fixed revision page changed", err)
	}
	if _, err = s.RemoteSnapshot(ctx, "other", p.ID, 1); err == nil {
		t.Fatal("foreign snapshot accessible")
	}
	if _, err = s.RemoteSource(ctx, "other", first.Entries[0].Source.ID); err == nil {
		t.Fatal("foreign remote source accessible")
	}
	var assets int
	if err = s.DB.QueryRow("SELECT COUNT(*) FROM source_assets").Scan(&assets); err != nil || assets != 2 {
		t.Fatal("expected one source asset per imported track", err)
	}
}

func TestRemotePlaylistObservationReplayAndReappearance(t *testing.T) {
	s := evidenceStore(t)
	ctx := context.Background()
	p := remoteImport(t, s, "owner", remoteBinding())
	initial := remotePublish(t, s, p, remoteObservation(1000, "a", "b"))
	suspect := remotePublish(t, s, p, remoteObservation(1001, "a"))
	job := remoteClaim(t, s, p)
	_, err := s.FinishRemoteSync(ctx, job, remoteObservation(1001, "a"))
	matchingError(t, err, "CONFLICT")
	if err = s.FailRemoteSync(ctx, job, &domain.Error{Code: "CONFLICT"}); err != nil {
		t.Fatal(err)
	}
	reappeared := remotePublish(t, s, p, remoteObservation(1002, "a", "b"))
	if len(reappeared.Entries) != 2 || reappeared.Entries[1].ID != initial.Entries[1].ID || reappeared.Entries[1].FirstMissingObservation != nil || reappeared.Entries[1].State != "present" {
		t.Fatal("reappearance retained removal suspicion")
	}
	again := remotePublish(t, s, p, remoteObservation(1003, "a"))
	if again.Entries[1].FirstMissingObservation == nil || *again.Entries[1].FirstMissingObservation == suspect.ObservationID {
		t.Fatal("old absence was reused as confirmation")
	}
	current, _ := s.RemotePlaylist(ctx, "owner", p.ID)
	if current.Stale || current.Error != nil {
		t.Fatal("success did not clear stale failure")
	}
}

func TestRemotePlaylistScopeImportIdempotencyAndSharedReferences(t *testing.T) {
	s := evidenceStore(t)
	ctx := context.Background()
	b := remoteBinding()
	p, merged, err := s.ImportRemotePlaylist(ctx, "owner", b, "import-once-key")
	if err != nil || merged {
		t.Fatal(err)
	}
	duplicate, merged, err := s.ImportRemotePlaylist(ctx, "owner", b, "import-other-key")
	if err != nil || !merged || duplicate.ID != p.ID {
		t.Fatal("same binding imported twice", err)
	}
	otherOwner := remoteImport(t, s, "other-owner", b)
	otherAccount := b
	otherAccount.AccountID = "test-account"
	accountPlaylist := remoteImport(t, s, "owner", otherAccount)
	for _, unrelated := range []playlists.RemotePlaylist{otherOwner, accountPlaylist} {
		if _, err := s.CancelRemoteSync(ctx, unrelated.Owner, unrelated.JobID); err != nil {
			t.Fatal(err)
		}
	}
	if p.ID == otherOwner.ID || p.ID == accountPlaylist.ID {
		t.Fatal("owner/account scopes collapsed")
	}
	changed := b
	changed.ExternalID = "456"
	wrongPlatform := changed
	wrongPlatform.Platform = "qqmusic"
	_, _, err = s.ImportRemotePlaylist(ctx, "owner", wrongPlatform, "wrong-platform-key")
	matchingError(t, err, "CONFLICT")
	_, _, err = s.ImportRemotePlaylist(ctx, "owner", changed, "import-once-key")
	matchingError(t, err, "CONFLICT")
	first := remotePublish(t, s, p, remoteObservation(1000, "a"))
	p2 := remoteImport(t, s, "owner", changed)
	observation := remoteObservation(1001, "a")
	observation.Playlist.ExternalID = "456"
	second := remotePublish(t, s, p2, observation)
	if first.Entries[0].Source.ID != second.Entries[0].Source.ID {
		t.Fatal("remote source identity changed by playlist")
	}
	if first.Entries[0].Source.PlaybackAvailability != "unsupported" {
		t.Fatal("metadata claimed playback")
	}
	list, err := s.RemotePlaylists(ctx, "other-owner", "", 101)
	if err != nil || len(list) != 1 || list[0].ID != otherOwner.ID {
		t.Fatal("playlist list leaked another owner", err)
	}
}

func TestRemotePlaylistAdditionTimesPersistPerOccurrenceAndRevision(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "playlists.sqlite")
	open := func() *sqlite.Store {
		t.Helper()
		store, err := sqlite.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	var first, other playlists.RemotePlaylist
	func() {
		store := open()
		defer store.Close()
		b := remoteBinding()
		first = remoteImport(t, store, "owner", b)
		o := remoteObservation(1000, "a", "a", "b")
		o.Entries[0].AddedAtMS, o.Entries[1].AddedAtMS = 100, 200
		remotePublish(t, store, first, o)
		next := remoteObservation(1001, "a", "a", "b")
		next.Entries[0].AddedAtMS = 110
		remotePublish(t, store, first, next)

		b.ExternalID = "456"
		other = remoteImport(t, store, "owner", b)
		o = remoteObservation(1002, "a")
		o.Playlist.ExternalID = b.ExternalID
		o.Entries[0].AddedAtMS = 300
		remotePublish(t, store, other, o)
	}()
	store := open()
	defer store.Close()
	for _, tc := range []struct {
		playlist string
		revision int64
		want     []int64
	}{{first.ID, 1, []int64{100, 200, 0}}, {first.ID, 2, []int64{110, 200, 0}}, {other.ID, 1, []int64{300}}} {
		snapshot, err := store.RemoteSnapshot(ctx, "owner", tc.playlist, tc.revision)
		if err != nil || len(snapshot.Entries) != len(tc.want) {
			t.Fatal("could not reopen the stored snapshot", err)
		}
		for i, want := range tc.want {
			got := snapshot.Entries[i].AddedAtMS
			if (got == nil) != (want == 0) || got != nil && *got != want {
				t.Fatalf("wrong stored addition time for playlist %s revision %d position %d", tc.playlist, tc.revision, i)
			}
		}
	}
}
