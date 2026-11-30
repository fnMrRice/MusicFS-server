package sqlite

import (
	"context"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// SetFavoritesSelection 在同一事务内展开选择、预检限额并更新收藏，不改动已有收藏时间。
func (s *Store) SetFavoritesSelection(ctx context.Context, owner string, selection library.TrackSelection, favorite bool) (personal.SelectionResult, error) {
	result := personal.SelectionResult{SourceTrackIDs: []string{}}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	tracks, err := resolveTrackSelection(ctx, tx, owner, selection)
	if err != nil {
		return result, err
	}
	if len(tracks) > personal.MaxFavorites {
		return result, domain.Fail("RATE_LIMITED", "Favorite selection limit reached")
	}
	rows, err := tx.QueryContext(ctx, "SELECT track_id FROM music_playlist_entries WHERE owner=? AND playlist_id='favorites' AND binding_id=''", owner)
	if err != nil {
		return result, err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		existing[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	missing := 0
	selected := map[string]bool{}
	var trackIDs []string
	for _, track := range tracks {
		result.SourceTrackIDs = append(result.SourceTrackIDs, track.ID)
		id, err := personalTrackID(ctx, tx, owner, track.ID)
		if err != nil {
			return result, err
		}
		// 不同来源可能属于同一首曲目，收藏仍按规范曲目身份去重。
		if selected[id] {
			continue
		}
		selected[id] = true
		trackIDs = append(trackIDs, id)
		if !existing[id] {
			missing++
		}
	}
	if favorite && len(existing)+missing > personal.MaxFavorites {
		return result, domain.Fail("RATE_LIMITED", "Favorite collection limit reached")
	}
	query := "DELETE FROM music_playlist_entries WHERE owner=? AND playlist_id='favorites' AND binding_id='' AND track_id=?"
	if favorite {
		query = "INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,position,created_at,updated_at) VALUES(?,'favorites','',?,?,0,?,?) ON CONFLICT(owner,playlist_id,binding_id,entry_id) DO NOTHING"
	}
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return result, err
	}
	defer stmt.Close()
	stamp := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	var additions []playlists.LocalEntry
	for _, id := range trackIDs {
		if existing[id] == favorite {
			continue
		}
		args := []any{owner, id}
		if favorite {
			args = append(args, id, stamp, stamp)
			additions = append(additions, playlists.LocalEntry{Source: playlists.SourceRef{TrackID: &id}})
		}
		if _, err = stmt.ExecContext(ctx, args...); err != nil {
			return result, err
		}
		result.Affected++
	}
	if err = queueLocalEntries(ctx, tx, owner, personal.Favorites, additions); err != nil {
		return result, err
	}
	if result.Affected > 0 {
		if err = bumpPersonalRevision(ctx, tx, owner, personal.Favorites); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}
