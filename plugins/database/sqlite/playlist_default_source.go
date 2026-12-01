package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// 已导入平台曲目与本地绑定合并为同一成员，原平台编号留在出处里。
func playlistTrackRef(ctx context.Context, tx *sql.Tx, owner string, ref playlists.SourceRef, forAddition bool) (playlists.SourceRef, error) {
	if ref.RemoteSourceID == nil {
		return ref, nil
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT s.track_id FROM remote_sources r
		JOIN tracks t ON t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id
		JOIN music_sources s ON s.owner=t.owner AND s.id=t.id WHERE r.owner=? AND r.id=? AND (?=0 OR t.ignored=0)`, owner, *ref.RemoteSourceID, forAddition).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, nil
	}
	return playlists.SourceRef{TrackID: &id}, err
}
