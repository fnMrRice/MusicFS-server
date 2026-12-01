package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// 只投递本次新加入的条目。改名、排序、重建和关联前已有的曲目都不触发写入。
func queuePlaylistEntries(ctx context.Context, tx *sql.Tx, owner, playlistID string, old, updated []playlists.PlaylistBinding) error {
	existing := map[string]bool{}
	for _, b := range old {
		for _, e := range b.Entries {
			existing[e.ID] = true
		}
	}
	var entries []playlists.LocalEntry
	for _, b := range updated {
		for _, entry := range b.Entries {
			if !existing[entry.ID] {
				entries = append(entries, entry)
			}
		}
	}
	return queueLocalEntries(ctx, tx, owner, playlistID, entries)
}

func queueLocalEntries(ctx context.Context, tx *sql.Tx, owner, playlistID string, entries []playlists.LocalEntry) error {
	if len(entries) == 0 {
		return nil
	}
	var links []playlistSyncTarget
	err := musicRows(ctx, tx, `SELECT l.id,l.instance_id,coalesce(p.plugin_id,'') FROM playlist_links l
		LEFT JOIN music_source_providers p ON p.provider_instance_id=l.instance_id
		WHERE l.owner=? AND l.playlist_id=? ORDER BY l.id`, func(rows *sql.Rows) error {
		var link playlistSyncTarget
		if err := rows.Scan(&link.id, &link.instance, &link.plugin); err != nil {
			return err
		}
		links = append(links, link)
		return nil
	}, owner, playlistID)
	if err != nil || len(links) == 0 {
		return err
	}
	var tracks []music.Track
	origins := map[string]*playlists.AddedFrom{}
	for _, entry := range entries {
		if entry.Source.TrackID == nil || !entry.AddedFrom.Valid() {
			return playlists.Invalid()
		}
		id := *entry.Source.TrackID
		if _, seen := origins[id]; !seen {
			origins[id] = entry.AddedFrom
			tracks = append(tracks, music.Track{ID: id})
		}
	}
	// 使用加入时的曲目默认来源为关联的平台歌单查找对应歌曲。
	if err := loadMusicRelations(ctx, tx, owner, tracks, explicitSources, albumContext{}); err != nil {
		return err
	}
	var sources []string
	sourceOrigins := map[string]*playlists.AddedFrom{}
	for _, track := range tracks {
		if track.SelectedSource != nil {
			sources = append(sources, track.SelectedSource.ID)
			sourceOrigins[track.SelectedSource.ID] = origins[track.ID]
		}
	}
	if len(sources) == 0 {
		return nil
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	var inputs []playlistVersion
	err = musicRows(ctx, tx, `SELECT m.provider_instance_id,coalesce(m.plugin_id,''),m.external_id,m.track_id,t.document,
		(SELECT json_group_array(a.name) FROM music_manual_album_tracks x JOIN music_albums a ON a.id=x.album_id
		WHERE x.track_id=m.track_id AND a.owner=m.owner),m.id
		FROM json_each(?) j JOIN music_sources m ON m.owner=? AND m.id=j.value
		JOIN tracks t ON t.owner=m.owner AND t.id=m.id ORDER BY j.key`, func(rows *sql.Rows) error {
		var rawAlbums []byte
		var sourceID string
		v, err := readPlaylistVersion(rows, &rawAlbums, &sourceID)
		if err != nil {
			return err
		}
		var albums []string
		if err := json.Unmarshal(rawAlbums, &albums); err != nil {
			return err
		}
		v.AlbumNames = append(v.AlbumNames, albums...)
		v.addedFrom = sourceOrigins[sourceID]
		inputs = append(inputs, v)
		return nil
	}, string(raw), owner)
	if err != nil {
		return err
	}
	return enqueuePlaylistVersions(ctx, tx, owner, links, inputs)
}
