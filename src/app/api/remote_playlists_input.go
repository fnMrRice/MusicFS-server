package api

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

type remotePage struct {
	after         string
	query         string
	kind          string
	newest        bool
	offset, limit int
}

type playlistPageKind int

const (
	playlistList playlistPageKind = iota
	searchablePlaylistList
	remoteSnapshot
	personalSnapshot
)

func remotePagination(r *http.Request, kind playlistPageKind) (remotePage, error) {
	p := remotePage{limit: 50}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return p, playlists.Invalid()
	}
	for key, values := range query {
		if len(values) != 1 {
			return p, playlists.Invalid()
		}
		switch key {
		case "order":
			if kind != personalSnapshot || values[0] != "addedDesc" {
				return p, playlists.Invalid()
			}
			p.newest = true
		case "kind":
			if kind != searchablePlaylistList || (values[0] != "user" && !personal.ValidKind(values[0])) {
				return p, playlists.Invalid()
			}
			p.kind = values[0]
		case "q":
			if kind != searchablePlaylistList {
				return p, playlists.Invalid()
			}
			p.query = values[0]
		case "limit":
			n, e := remoteInteger(values[0], 1, playlists.MaxPageSize)
			if e != nil {
				return p, e
			}
			p.limit = int(n)
		case "offset":
			if kind != remoteSnapshot && kind != personalSnapshot {
				return p, playlists.Invalid()
			}
			n, e := remoteInteger(values[0], 0, playlists.MaxSnapshotEntries)
			if e != nil {
				return p, e
			}
			p.offset = int(n)
		case "after":
			if (kind != playlistList && kind != searchablePlaylistList) || !playlists.ValidID(values[0]) {
				return p, playlists.Invalid()
			}
			p.after = values[0]
		default:
			return p, playlists.Invalid()
		}
	}
	return p, nil
}

func remoteInteger(raw string, minimum, maximum int64) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < minimum || n > maximum || strconv.FormatInt(n, 10) != raw {
		return 0, playlists.Invalid()
	}
	return n, nil
}
