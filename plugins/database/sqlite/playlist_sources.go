package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

type playlistSourceIDs map[string]map[string]bool

func (ids playlistSourceIDs) add(source playlists.SourceRef) error {
	if err := source.Validate(); err != nil {
		return err
	}
	table, id := "tracks", source.SourceTrackID
	if source.TrackID != nil {
		table, id = "music_tracks", source.TrackID
	}
	if source.RemoteSourceID != nil {
		table, id = "remote_sources", source.RemoteSourceID
	}
	if ids[table] == nil {
		ids[table] = make(map[string]bool)
	}
	ids[table][*id] = true
	return nil
}

// 每种来源只查询一次。按请求的标识查主键，避免扫描用户的整个曲库。
func (ids playlistSourceIDs) checkVisible(ctx context.Context, tx *sql.Tx, owner string) error {
	for table, group := range ids {
		raw, err := json.Marshal(slices.Collect(maps.Keys(group)))
		if err != nil {
			return err
		}
		var missing bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?) AS requested
			WHERE NOT EXISTS(SELECT 1 FROM `+table+` AS source WHERE source.id=requested.value AND source.owner=?))`,
			string(raw), owner).Scan(&missing)
		if err != nil {
			return err
		}
		if missing {
			return remoteNotFound(sql.ErrNoRows)
		}
	}
	return nil
}

func playlistSourceGroup(ctx context.Context, tx *sql.Tx, owner string, source playlists.SourceRef) ([]playlists.SourceRef, error) {
	if err := source.Validate(); err != nil {
		return nil, err
	}
	if source.TrackID != nil {
		var found int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM music_tracks WHERE owner=? AND id=?", owner, *source.TrackID).Scan(&found); err != nil {
			return nil, remoteNotFound(err)
		}
		return []playlists.SourceRef{source}, nil
	}
	if source.RemoteSourceID != nil {
		if _, err := readRemoteSource(tx.QueryRowContext(ctx, "SELECT document FROM remote_sources WHERE owner=? AND id=?", owner, *source.RemoteSourceID)); err != nil {
			return nil, err
		}
		return []playlists.SourceRef{source}, nil
	}
	return nil, playlists.Invalid()
}
