package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// 只投递本次新加入的条目。改名、排序、重建、改选来源和关联前已有的曲目都不触发写入。
func queuePlaylistEntries(ctx context.Context, tx *sql.Tx, owner, playlistID string, old, updated []playlists.PlaylistBinding) error {
	existing := map[string]bool{}
	for _, b := range old {
		for _, e := range b.Entries {
			existing[e.ID] = true
		}
	}
	var refs []playlists.SourceRef
	for _, b := range updated {
		for _, entry := range b.Entries {
			if !existing[entry.ID] {
				refs = append(refs, entry.Source)
			}
		}
	}
	return queuePlaylistSources(ctx, tx, owner, playlistID, refs)
}

func queuePlaylistSources(ctx context.Context, tx *sql.Tx, owner, playlistID string, refs []playlists.SourceRef) error {
	if len(refs) == 0 {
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
	auto := map[string]string{}
	for _, ref := range refs {
		if ref.TrackID != nil && ref.ForcedSourceID == nil {
			if _, seen := auto[*ref.TrackID]; !seen {
				auto[*ref.TrackID] = ""
				tracks = append(tracks, music.Track{ID: *ref.TrackID})
			}
		}
	}
	// 自动选源沿用曲库的人工默认、可用性和音质顺序，批量读取涉及的曲目。
	if err := loadMusicRelations(ctx, tx, owner, tracks, false, albumContext{}); err != nil {
		return err
	}
	for _, t := range tracks {
		if t.SelectedSource != nil {
			auto[t.ID] = t.SelectedSource.ID
		}
	}
	type source struct {
		Local  string `json:"local,omitempty"`
		Remote string `json:"remote,omitempty"`
	}
	sources := make([]source, 0, len(refs))
	for _, ref := range refs {
		var s source
		switch {
		case ref.RemoteSourceID != nil:
			s.Remote = *ref.RemoteSourceID
		case ref.SourceTrackID != nil:
			s.Local = *ref.SourceTrackID
		case ref.ForcedSourceID != nil:
			s.Local = *ref.ForcedSourceID
		case ref.TrackID != nil:
			s.Local = auto[*ref.TrackID]
		}
		sources = append(sources, s)
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	var inputs []playlistVersion
	err = musicRows(ctx, tx, `SELECT coalesce(m.provider_instance_id,r.instance_id),coalesce(m.plugin_id,p.plugin_id,''),
		coalesce(m.external_id,r.external_id),coalesce(m.track_id,rs.track_id,''),
		coalesce(t.document,CASE WHEN json_array_length(json_extract(r.document,'$._playlistMatch.composers'))>0
			THEN json_extract(r.document,'$._playlistMatch') END,rt.document,json_extract(r.document,'$._playlistMatch'),'{}'),
		(SELECT json_group_array(a.name) FROM music_manual_album_tracks x JOIN music_albums a ON a.id=x.album_id
			WHERE x.track_id=coalesce(m.track_id,rs.track_id) AND a.owner=coalesce(m.owner,r.owner))
		FROM json_each(?) j
		LEFT JOIN music_sources m ON m.owner=? AND m.id=json_extract(j.value,'$.local')
		LEFT JOIN tracks t ON t.owner=m.owner AND t.id=m.id
		LEFT JOIN remote_sources r ON r.owner=? AND r.id=json_extract(j.value,'$.remote')
		LEFT JOIN music_source_providers p ON p.provider_instance_id=r.instance_id
		LEFT JOIN tracks rt ON rt.owner=r.owner AND rt.provider=r.instance_id AND rt.external_id=r.external_id
		LEFT JOIN music_sources rs ON rs.owner=rt.owner AND rs.id=rt.id
		WHERE m.id IS NOT NULL OR r.id IS NOT NULL ORDER BY j.key`, func(rows *sql.Rows) error {
		var rawAlbums []byte
		v, err := readPlaylistVersion(rows, &rawAlbums)
		if err != nil {
			return err
		}
		var albums []string
		if err := json.Unmarshal(rawAlbums, &albums); err != nil {
			return err
		}
		v.AlbumNames = append(v.AlbumNames, albums...)
		inputs = append(inputs, v)
		return nil
	}, string(raw), owner, owner)
	if err != nil {
		return err
	}
	return enqueuePlaylistVersions(ctx, tx, owner, links, inputs)
}
