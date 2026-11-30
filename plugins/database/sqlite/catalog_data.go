package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/catalog"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

type catalogTrack struct {
	catalog.Track
	directories []catalog.Directory
	albumIDs    []string
	albumNames  []string
}
type catalogData struct {
	tracks   []catalogTrack
	albums   []catalog.Album
	members  map[string][]string
	revision string
}

type catalogDirectoryKey struct{ provider, root, path string }

const maxCatalogPathBytes = 4096
const maxCatalogDirectoryDepth = 256

func catalogID(owner, provider, kind, value string) string {
	b, _ := json.Marshal([]string{owner, provider, kind, value})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:24])
}
func artistID(owner, provider, name string) string {
	return catalogID(owner, provider, "artist-credit", name)
}
func directoryID(owner, provider, root, relative string) string {
	return catalogID(owner, provider, "directory:"+root, relative)
}

func catalogDirectories(owner, provider, root, filename string, cache map[catalogDirectoryKey][]catalog.Directory, bytes *int) ([]catalog.Directory, error) {
	if len(filename) > maxCatalogPathBytes {
		return nil, domain.Fail("RATE_LIMITED", "Catalog directory path exceeds its resource budget")
	}
	filename = strings.ReplaceAll(filename, "\\", "/")
	if strings.TrimSpace(root) == "" || strings.ContainsAny(root, "/\\") || strings.IndexFunc(root, unicode.IsControl) >= 0 || strings.TrimSpace(filename) == "" || !fs.ValidPath(filename) || filename == "." || strings.Contains(filename, ":") || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return nil, nil
	}
	if strings.Count(filename, "/") > maxCatalogDirectoryDepth {
		return nil, domain.Fail("RATE_LIMITED", "Catalog directory depth exceeds its resource budget")
	}
	directory := path.Dir(filename)
	key := catalogDirectoryKey{provider, root, directory}
	if existing, ok := cache[key]; ok {
		return existing, nil
	}
	result := []catalog.Directory{}
	for {
		*bytes += 256 + len(path.Base(directory)) + len(provider) + len(root)
		if *bytes > catalog.MaxSnapshotBytes {
			return nil, domain.Fail("RATE_LIMITED", "Catalog directory index exceeds its resource budget")
		}
		id := directoryID(owner, provider, root, directory)
		item := catalog.Directory{ID: id, ProviderInstanceID: provider, RootID: root, Name: path.Base(directory)}
		if directory == "." || directory == "/" {
			item.Name = "Root"
			result = append(result, item)
			break
		}
		parent := directoryID(owner, provider, root, path.Dir(directory))
		item.ParentID = &parent
		result = append(result, item)
		next := path.Dir(directory)
		if next == directory {
			break
		}
		directory = next
	}
	cache[key] = result
	return result, nil
}

func readCatalogData(ctx context.Context, tx *sql.Tx, owner, provider string) (catalogData, error) {
	data := catalogData{tracks: []catalogTrack{}, albums: []catalog.Album{}, members: map[string][]string{}}
	rows, err := tx.QueryContext(ctx, ordinaryMusicSources+`SELECT t.document,t.root_id,t.path,ms.track_id,EXISTS(SELECT 1 FROM music_playlist_entries f JOIN music_sources s ON s.owner=f.owner AND s.track_id=f.track_id WHERE f.owner=t.owner AND f.playlist_id='favorites' AND f.binding_id='' AND s.id=t.id) FROM tracks t JOIN music_sources ms ON ms.id=t.id AND ms.owner=t.owner WHERE t.owner=? AND (?='' OR t.provider=?) AND `+ordinaryMusicTrack+` ORDER BY t.id LIMIT ?`, owner, owner, provider, provider, catalog.MaxItems+1)
	if err != nil {
		return data, err
	}
	bytes := 0
	directoryCache := map[catalogDirectoryKey][]catalog.Directory{}
	for rows.Next() {
		var raw []byte
		var root, filename, trackID string
		var item catalogTrack
		if err = rows.Scan(&raw, &root, &filename, &trackID, &item.Favorite); err != nil {
			rows.Close()
			return data, err
		}
		bytes += len(raw) + len(root) + len(filename)
		if len(data.tracks) == catalog.MaxItems || bytes > catalog.MaxSnapshotBytes {
			rows.Close()
			return data, domain.Fail("RATE_LIMITED", "Catalog query exceeds its resource budget")
		}
		if err = json.Unmarshal(raw, &item.Track.Track); err != nil {
			rows.Close()
			return data, err
		}
		item.RootID = root
		item.Source = playlists.SourceRef{TrackID: &trackID}
		item.directories, err = catalogDirectories(owner, item.ProviderID, root, filename, directoryCache, &bytes)
		if err != nil {
			rows.Close()
			return data, err
		}
		if len(item.directories) > 0 {
			item.DirectoryID = item.directories[0].ID
		}
		data.tracks = append(data.tracks, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	coverTracks := make([]*library.Track, len(data.tracks))
	for i := range data.tracks {
		coverTracks[i] = &data.tracks[i].Track.Track
	}
	if err = populateTrackCovers(ctx, tx, owner, coverTracks...); err != nil {
		return data, err
	}
	rows, err = tx.QueryContext(ctx, ordinaryMusicSources+`SELECT a.id,a.provider_id,a.name,a.revision,(SELECT b.object_id FROM album_cover_heads h JOIN album_cover_bindings b ON b.id=h.binding_id JOIN media_content_objects o ON o.id=b.object_id JOIN tracks t ON t.id=b.source_id AND t.owner=b.owner AND t.asset_id=b.asset_id AND t.version=b.asset_version JOIN source_assets v ON v.id=b.asset_id AND v.owner=b.owner AND v.current=1 WHERE h.owner=a.owner AND h.target_kind='sourceAlbum' AND h.target_id=a.id AND b.target_revision=a.revision AND o.state='available' AND `+ordinaryMusicTrack+`) FROM source_albums a WHERE a.owner=? AND (?='' OR a.provider_id=?) AND `+ordinaryMusicAlbum+` ORDER BY a.id LIMIT ?`, owner, owner, provider, provider, catalog.MaxItems+1)
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var a catalog.Album
		a.Artists = []string{}
		if err = rows.Scan(&a.ID, &a.ProviderInstanceID, &a.Name, &a.Revision, &a.CoverObjectID); err != nil {
			rows.Close()
			return data, err
		}
		bytes += 256 + len(a.ID) + len(a.ProviderInstanceID) + len(a.Name)
		if len(data.albums) == catalog.MaxItems || bytes > catalog.MaxSnapshotBytes {
			rows.Close()
			return data, domain.Fail("RATE_LIMITED", "Catalog album budget exceeded")
		}
		data.albums = append(data.albums, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	rows, err = tx.QueryContext(ctx, ordinaryMusicSources+`SELECT m.album_id,m.source_id FROM source_album_members m JOIN source_albums a ON a.id=m.album_id JOIN tracks t ON t.id=m.source_id AND t.owner=a.owner AND t.provider=a.provider_id WHERE a.owner=? AND (?='' OR a.provider_id=?) AND `+ordinaryMusicTrack+` ORDER BY m.album_id,m.position`, owner, owner, provider, provider)
	if err != nil {
		return data, err
	}
	membershipCount := 0
	for rows.Next() {
		var album, track string
		if err = rows.Scan(&album, &track); err != nil {
			rows.Close()
			return data, err
		}
		membershipCount++
		bytes += 64 + len(album) + len(track)
		if membershipCount > catalog.MaxItems*4 || bytes > catalog.MaxSnapshotBytes {
			rows.Close()
			return data, domain.Fail("RATE_LIMITED", "Catalog membership budget exceeded")
		}
		data.members[album] = append(data.members[album], track)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	indices := map[string]int{}
	for i, t := range data.tracks {
		indices[t.ID] = i
	}
	for i := range data.albums {
		if err = ctx.Err(); err != nil {
			return data, err
		}
		a := &data.albums[i]
		seenArtists := map[string]bool{}
		for _, id := range data.members[a.ID] {
			index, ok := indices[id]
			if !ok {
				continue
			}
			t := &data.tracks[index]
			t.albumIDs = append(t.albumIDs, a.ID)
			t.albumNames = append(t.albumNames, a.Name)
			for _, artist := range t.Artists {
				if seenArtists[artist] {
					continue
				}
				bytes += 64 + len(artist)
				if bytes > catalog.MaxSnapshotBytes {
					return data, domain.Fail("RATE_LIMITED", "Catalog album credits exceed their resource budget")
				}
				seenArtists[artist] = true
				a.Artists = append(a.Artists, artist)
			}
			a.TrackCount++
		}
		slices.Sort(a.Artists)
	}
	var libraryRevision, favoriteRevision int64
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM library_revision").Scan(&libraryRevision); err != nil {
		return data, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT revision FROM personal_collection_revisions WHERE owner=? AND kind='favorites'),0)", owner).Scan(&favoriteRevision); err != nil {
		return data, err
	}
	state, _ := json.Marshal(data.albums)
	digest := sha256.Sum256(append([]byte(fmt.Sprintf("%d:%d:", libraryRevision, favoriteRevision)), state...))
	data.revision = hex.EncodeToString(digest[:])
	return data, nil
}

// 文件夹按来源展示文件，通过逻辑曲目读取当前的歌手与专辑，避免按原始标签匹配同名实体。
func populateCatalogMusicRelations(ctx context.Context, tx *sql.Tx, owner string, tracks []catalogTrack) error {
	if len(tracks) == 0 {
		return nil
	}
	ids := make([]string, len(tracks))
	bySource := make(map[string]*catalogTrack, len(tracks))
	for i := range tracks {
		ids[i] = tracks[i].ID
		bySource[ids[i]] = &tracks[i]
	}
	raw, _ := json.Marshal(ids)
	bytes := 0
	tagProviders := map[string]string{}
	err := musicRows(ctx, tx, `WITH selected AS (
 SELECT id,owner,track_id FROM music_sources WHERE owner=? AND id IN (SELECT value FROM json_each(?))
), relations AS (
 SELECT s.id AS source_id,'artist' AS kind,a.id,a.name,x.position,'' AS tag_provider FROM selected s
 JOIN music_track_artists x ON x.track_id=s.track_id JOIN music_artists a ON a.owner=s.owner AND a.id=x.artist_id
 UNION ALL
 SELECT s.id,'album',a.id,a.name,0,`+passiveAlbumProvider+` FROM selected s
 JOIN music_album_tracks x ON x.track_id=s.track_id JOIN music_albums a ON a.owner=s.owner AND a.id=x.album_id
 WHERE `+ordinaryMusicAlbumMetadata+`
) SELECT source_id,kind,id,name,tag_provider FROM relations ORDER BY source_id,kind,position,name COLLATE NOCASE,id`, func(rows *sql.Rows) error {
		var sourceID, kind, id, name, tagProvider string
		if err := rows.Scan(&sourceID, &kind, &id, &name, &tagProvider); err != nil {
			return err
		}
		bytes += 64 + len(id) + len(name) + len(tagProvider)
		if bytes > catalog.MaxSnapshotBytes {
			return domain.Fail("RATE_LIMITED", "Catalog track relations exceed their resource budget")
		}
		track := bySource[sourceID]
		if kind == "album" {
			track.Albums = append(track.Albums, catalog.MusicAlbumRef{ID: id, Name: name})
			tagProviders[id] = tagProvider
		} else {
			track.CatalogArtists = append(track.CatalogArtists, catalog.MusicArtistRef{ID: id, Name: name})
		}
		return nil
	}, owner, string(raw))
	if err != nil {
		return err
	}
	for i := range tracks {
		track := &tracks[i]
		track.Albums = displayAlbums(track.Albums, albumContext{providerID: track.ProviderID}, func(a catalog.MusicAlbumRef) albumCredit {
			return albumCredit{a.ID, a.Name, tagProviders[a.ID]}
		})
	}
	return nil
}
