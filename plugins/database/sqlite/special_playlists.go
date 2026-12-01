package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func specialPlaylist(ctx context.Context, tx *sql.Tx, owner, id string) (playlists.Playlist, error) {
	p := playlists.Playlist{ID: id, Kind: id, Name: "Favorites", RuleRevision: 1, Bindings: []playlists.PlaylistBinding{}}
	if id == personal.Recent {
		p.Name = "Recently played"
		if err := pruneRecent(ctx, tx, owner); err != nil {
			return p, err
		}
	}
	// 迁移会为已有账号创建两种歌单，首次读取同样可为新账号初始化。
	_, err := tx.ExecContext(ctx, "INSERT INTO personal_collection_revisions(owner,kind) VALUES(?,?) ON CONFLICT(owner,kind) DO NOTHING", owner, id)
	if err != nil {
		return p, err
	}
	var created, updated string
	err = tx.QueryRowContext(ctx, "SELECT revision+1,created_at,updated_at FROM personal_collection_revisions WHERE owner=? AND kind=?", owner, id).Scan(&p.SnapshotRevision, &created, &updated)
	if err != nil {
		return p, err
	}
	if p.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return p, err
	}
	p.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return p, err
}

func specialSnapshot(ctx context.Context, tx *sql.Tx, owner, id string, revision int64) (playlists.AggregateSnapshot, error) {
	p, err := specialPlaylist(ctx, tx, owner, id)
	snap := playlists.AggregateSnapshot{PlaylistID: id, Revision: p.SnapshotRevision, RuleRevision: p.RuleRevision, CreatedAt: p.UpdatedAt, Dependencies: []playlists.Dependency{}, Entries: []playlists.AggregateEntry{}, NeedsConfirmation: []string{}}
	if err != nil {
		return snap, err
	}
	if snap.Revision != revision {
		return snap, domain.Fail("CURSOR_EXPIRED", "Special playlist changed; reload the current revision")
	}
	snap.MatchingRevision, err = matchingRevision(ctx, tx, owner)
	if err != nil {
		return snap, err
	}
	err = musicRows(ctx, tx, `SELECT p.entry_id,p.track_id,p.forced_source_id,p.created_at FROM music_playlist_entries p WHERE p.owner=? AND p.playlist_id=? AND p.binding_id='' AND `+visiblePersonalEntry+` ORDER BY p.updated_at DESC,p.entry_id`, func(r *sql.Rows) error {
		entry := playlists.AggregateEntry{Position: len(snap.Entries), Provenance: []playlists.Provenance{}}
		var created string
		if err := r.Scan(&entry.ID, &entry.Source.TrackID, &entry.Source.ForcedSourceID, &created); err != nil {
			return err
		}
		added, err := time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return err
		}
		entry.AddedAt = added
		snap.AddedOrder = append(snap.AddedOrder, len(snap.Entries))
		snap.Entries = append(snap.Entries, entry)
		return nil
	}, owner, id)
	if err != nil {
		return snap, err
	}
	slices.SortFunc(snap.AddedOrder, func(i, j int) int {
		a, b := snap.Entries[i], snap.Entries[j]
		return cmp.Or(b.AddedAt.Compare(a.AddedAt), cmp.Compare(a.ID, b.ID))
	})
	return snap, nil
}
