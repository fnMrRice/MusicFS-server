package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/migrations"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func TestPublishedPlaylistAddedOrderSurvivesReorderAndMigration(t *testing.T) {
	s, _, tracks := matchingFixture(t, 4)
	ctx := t.Context()
	a, b, c, d := tracks[0].ID, tracks[1].ID, tracks[2].ID, tracks[3].ID
	child := playlistCreate(t, s, "admin", "Child", localBinding(a))
	childBinding := playlists.PlaylistBinding{Kind: "playlist", TargetID: &child.ID}
	parent := playlistCreate(t, s, "admin", "Parent", childBinding, localBinding(b, c))
	first := playlistBuild(t, s, "admin", parent)
	edit := func(p playlists.Playlist, bindings []playlists.PlaylistBinding) playlists.Playlist {
		t.Helper()
		updated, err := s.EditPlaylist(ctx, "admin", p.ID, playlists.EditPlaylistRequest{
			ExpectedRevision: p.RuleRevision, Name: p.Name, Bindings: bindings,
		}, domain.NewID())
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	// 子歌单中新增的曲目展开在已有 B、C 之前。
	child.Bindings[0].Entries = append(child.Bindings[0].Entries, localBinding(d).Entries...)
	edit(child, child.Bindings)
	second := playlistBuild(t, s, "admin", parent)
	parent = edit(parent, []playlists.PlaylistBinding{parent.Bindings[1], parent.Bindings[0]})
	third := playlistBuild(t, s, "admin", parent)
	parent = edit(parent, parent.Bindings[:1])
	playlistBuild(t, s, "admin", parent)
	parent = edit(parent, append([]playlists.PlaylistBinding{childBinding}, parent.Bindings...))
	fifth := playlistBuild(t, s, "admin", parent)
	api := playlists.NewAggregate(s)
	check := func(revision int64, newest bool, offset, limit int, expected ...string) {
		t.Helper()
		page, err := api.Page(ctx, "admin", parent.ID, revision, offset, limit, newest)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(page.Items))
		for i, entry := range page.Items {
			if newest && entry.Position != offset+i {
				t.Fatalf("unexpected rank: %d", entry.Position)
			}
			id := *entry.Source.SourceTrackID
			added := first.CreatedAt
			switch {
			case revision == fifth.Revision && (id == a || id == d):
				added = fifth.CreatedAt
			case id == d:
				added = second.CreatedAt
			}
			if added.IsZero() || !entry.AddedAt.Equal(added) {
				t.Fatalf("entry %s added at %s, want %s", id, entry.AddedAt.Format(time.RFC3339Nano), added.Format(time.RFC3339Nano))
			}
			got = append(got, id)
		}
		if !slices.Equal(got, expected) {
			t.Fatalf("revision %d: got %v, want %v", revision, got, expected)
		}
	}
	verify := func() {
		check(first.Revision, true, 0, 3, c, b, a)
		check(second.Revision, false, 0, 4, a, d, b, c)
		check(second.Revision, true, 0, 2, d, c)
		check(second.Revision, true, 2, 2, b, a)
		check(third.Revision, false, 0, 4, b, c, a, d)
		check(third.Revision, true, 0, 4, d, c, b, a)
		check(fifth.Revision, true, 0, 4, d, a, c, b)
	}
	verify()
	// 模拟升级前的历史文档，同一份迁移应还原所有固定修订的加入顺序。
	if _, err := s.DB.ExecContext(ctx, `UPDATE personal_playlist_snapshots SET document=CAST(json_set(
    json_remove(CAST(document AS TEXT),'$.addedOrder'),'$.entries',
    (SELECT json_group_array(json_remove(j.value,'$.addedAt') ORDER BY j.key) FROM json_each(CAST(document AS TEXT),'$.entries') j)
  ) AS BLOB)`); err != nil {
		t.Fatal(err)
	}
	steps, err := migrations.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.ExecContext(ctx, steps[57].SQL); err != nil {
		t.Fatal(err)
	}
	verify()
}
