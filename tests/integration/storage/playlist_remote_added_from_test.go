package storage_test

import (
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestRemotePlaylistAddedFrom(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { checkRemotePlaylistAddedFrom(t, evidenceStore(t)) })
	t.Run("postgres", func(t *testing.T) {
		s, err := storage.Open(t.Context(), "postgres", storage.Options{DataRoot: t.TempDir(), Values: testkit.PostgresOptions(t)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		checkRemotePlaylistAddedFrom(t, s)
	})
}

func checkRemotePlaylistAddedFrom(t *testing.T, s storage.Backend) {
	t.Helper()
	ctx := t.Context()
	binding := remoteBinding()
	binding.AccountID = "account"
	p, err := s.CreatePlaylist(ctx, "admin", playlists.CreatePlaylistRequest{Name: "Mix"}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.LinkPlaylist(ctx, "admin", binding, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	origin := &playlists.AddedFrom{Kind: "search", Query: "现场", ProviderInstanceID: binding.InstanceID}
	entries := playlists.PlaylistBinding{Kind: "local"}
	for _, id := range []string{"11", "22"} {
		track, err := s.PublishOnlineTrack(ctx, "admin", binding.InstanceID, online.Track{ExternalID: id, Title: id})
		if err != nil {
			t.Fatal(err)
		}
		entries.Entries = append(entries.Entries, playlists.LocalEntry{Source: playlists.SourceRef{TrackID: &track.ID}, AddedFrom: origin})
	}
	if _, err = s.EditPlaylist(ctx, "admin", p.ID, playlists.EditPlaylistRequest{ExpectedRevision: p.RuleRevision, Name: p.Name,
		Bindings: []playlists.PlaylistBinding{entries}}, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	read := func(owner string, ref playlists.RemoteRef, stamp int64, expect bool) {
		t.Helper()
		got, err := s.PlaylistAddedFrom(ctx, owner, ref, map[string]int64{"11": stamp, "22": stamp})
		want := map[string]playlists.AddedFrom{}
		if expect {
			want["11"] = *origin
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("playlist membership lookup for %q %+v at %d: got %+v, want %+v (%v)", owner, ref, stamp, got, want, err)
		}
	}
	const stamp = int64(1712345678912)
	read("admin", binding.RemoteRef, stamp, false)
	first, err := s.NextPlaylistAddition(ctx)
	if err != nil || first == nil || first.TrackID != "11" || !reflect.DeepEqual(first.AddedFrom, origin) {
		t.Fatalf("pending origin: %+v (%v)", first, err)
	}
	if err = s.ConfirmPlaylistAddition(ctx, first.ID, "22", stamp); err == nil {
		t.Fatal("accepted another track's receipt")
	}
	if err = s.ConfirmPlaylistAddition(ctx, first.ID, "11", 0); err == nil {
		t.Fatal("accepted receipt without membership timestamp")
	}
	if err = s.FinishPlaylistAddition(ctx, first.ID, "NETWORK_ERROR", 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.ConfirmPlaylistAddition(ctx, first.ID, "11", stamp); err != nil {
			t.Fatal(err)
		}
	}
	second, err := s.NextPlaylistAddition(ctx)
	if err != nil || second == nil || second.TrackID != "22" {
		t.Fatal(second, err)
	}
	// 平台原先已存在的曲目走普通结项，不建立来源凭据。
	if err = s.FinishPlaylistAddition(ctx, second.ID, "", 0); err != nil {
		t.Fatal(err)
	}
	read("admin", binding.RemoteRef, stamp, true)
	read("admin", binding.RemoteRef, stamp+1, false)
	read("admin", binding.RemoteRef, 0, false)
	read("other", binding.RemoteRef, stamp, false)
	for _, ref := range []playlists.RemoteRef{
		{AccountID: "other", InstanceID: binding.InstanceID, ExternalID: binding.ExternalID},
		{AccountID: binding.AccountID, InstanceID: "other", ExternalID: binding.ExternalID},
		{AccountID: binding.AccountID, InstanceID: binding.InstanceID, ExternalID: "other"},
		{InstanceID: binding.InstanceID, ExternalID: binding.ExternalID},
	} {
		read("admin", ref, stamp, false)
	}
	checkImportedOrigin(t, s, binding, link.RemotePlaylistID, stamp, origin)
	if err = s.UnlinkPlaylist(ctx, "admin", binding.RemoteRef, p.ID); err != nil {
		t.Fatal(err)
	}
	read("admin", binding.RemoteRef, stamp, true)
}

func checkImportedOrigin(t *testing.T, s storage.Backend, binding playlists.Binding, remoteID string, stamp int64, origin *playlists.AddedFrom) {
	t.Helper()
	ctx := t.Context()
	p, err := s.CreatePlaylist(ctx, "admin", playlists.CreatePlaylistRequest{Name: "Observed playlist",
		Bindings: []playlists.PlaylistBinding{{Kind: "remote", TargetID: &remoteID}}}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	for i, current := range []int64{stamp, -1, 0, stamp + 1} {
		if i != 0 {
			remote, err := s.RemotePlaylist(ctx, "admin", remoteID)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = s.QueueRemoteSync(ctx, "admin", remoteID, remote.BindingRevision, binding, domain.NewID()); err != nil {
				t.Fatal(err)
			}
		}
		job, err := s.ClaimRemoteSync(ctx)
		if err != nil || job.PlaylistID != remoteID {
			t.Fatal(job, err)
		}
		observation := remoteObservation(1000+int64(i), "22")
		observation.Entries[0].AddedAtMS = stamp
		if current >= 0 {
			observation = remoteObservation(1000+int64(i), "11", "22")
			observation.Entries[0].AddedAtMS = current
			observation.Entries[1].AddedAtMS = stamp
		}
		published, err := s.FinishRemoteSync(ctx, job, observation)
		if err != nil {
			t.Fatal(err)
		}
		if current == 0 && (published.Entries[0].AddedAtMS == nil || *published.Entries[0].AddedAtMS != stamp) {
			t.Fatal("missing timestamp should still retain the previous sorting time")
		}
		snap, err := s.RebuildPlaylist(ctx, "admin", p.ID, playlists.RebuildRequest{ExpectedRuleRevision: p.RuleRevision}, domain.NewID())
		if err != nil || len(snap.Entries) != 2 {
			t.Fatal(snap, err)
		}
		var want *playlists.AddedFrom
		if i == 0 {
			want = origin
		}
		for j, entry := range snap.Entries {
			if j == 1 {
				want = nil
			}
			if len(entry.Provenance) != 1 || !reflect.DeepEqual(entry.AddedFrom, want) || !reflect.DeepEqual(entry.Provenance[0].AddedFrom, want) {
				t.Fatalf("snapshot %d, entry %d: %+v, want origin %+v", i, j, entry, want)
			}
		}
	}
}
