package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// 本地成员仅保存规范曲目。远程绑定的原始平台曲目由快照维护。
func saveMusicPlaylistEntries(ctx context.Context, tx *sql.Tx, owner string, p playlists.Playlist) error {
	keep := [][2]string{}
	for _, binding := range p.Bindings {
		for pos, entry := range binding.Entries {
			ref := entry.Source
			if ref.TrackID == nil {
				return playlists.Invalid()
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,position)
				VALUES(?,?,?,?,?,?) ON CONFLICT(owner,playlist_id,binding_id,entry_id) DO UPDATE SET
				track_id=excluded.track_id,position=excluded.position,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now')
				WHERE music_playlist_entries.track_id<>excluded.track_id OR music_playlist_entries.position<>excluded.position`,
				owner, p.ID, binding.ID, entry.ID, *ref.TrackID, pos)
			if err != nil {
				return err
			}
			keep = append(keep, [2]string{binding.ID, entry.ID})
		}
	}
	encoded, err := json.Marshal(keep)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM music_playlist_entries WHERE owner=? AND playlist_id=? AND binding_id<>''
		AND (binding_id,entry_id) NOT IN (SELECT json_extract(value,'$[0]'),json_extract(value,'$[1]') FROM json_each(?))`, owner, p.ID, string(encoded))
	return err
}

// 绑定与远程出处由现有快照管理；本地曲目从条目表读取。
func readMusicPlaylistEntries(ctx context.Context, tx *sql.Tx, owner string, p *playlists.Playlist) error {
	rows, err := tx.QueryContext(ctx, `SELECT binding_id,entry_id,track_id FROM music_playlist_entries
		WHERE owner=? AND playlist_id=? AND binding_id<>''`, owner, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	refs := map[[2]string]playlists.SourceRef{}
	for rows.Next() {
		var binding, entry, track string
		if err = rows.Scan(&binding, &entry, &track); err != nil {
			return err
		}
		refs[[2]string{binding, entry}] = playlists.SourceRef{TrackID: &track}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range p.Bindings {
		binding := &p.Bindings[i]
		for j := range binding.Entries {
			entry := &binding.Entries[j]
			if ref, ok := refs[[2]string{binding.ID, entry.ID}]; ok {
				entry.Source = ref
			}
		}
	}
	return nil
}
