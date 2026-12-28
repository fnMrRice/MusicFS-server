package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/catalog"
)

func catalogText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
func catalogFormat(t catalogTrack) string {
	if t.Container != nil && *t.Container != "" {
		return strings.ToLower(*t.Container)
	}
	return strings.ToLower(catalogText(t.Codec))
}
func catalogMatches(text, query string) bool {
	text = strings.ToLower(text)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

func catalogTrackMatches(t *catalogTrack, query string) bool {
	if query == "" {
		return true
	}
	fields := make([]string, 0, 3+len(t.Artists)+len(t.albumNames))
	fields = append(fields, t.DisplayName, catalogText(t.Title), catalogText(t.Album))
	fields = append(fields, t.Artists...)
	fields = append(fields, t.albumNames...)
	return catalogMatches(strings.Join(fields, " "), query)
}

func catalogTrackFilter(owner string, t catalogTrack, q catalog.Query) bool {
	if q.RootID != "" && t.RootID != q.RootID || q.Format != "" && catalogFormat(t) != q.Format || len(q.Formats) > 0 && !slices.Contains(q.Formats, catalogFormat(t)) || q.FavoriteOnly && !t.Favorite || q.AvailableOnly && t.Availability != "available" {
		return false
	}
	if len(q.Availability) > 0 && !slices.Contains(q.Availability, t.Availability) {
		return false
	}
	if q.SourceAlbumID != "" && !slices.Contains(t.albumIDs, q.SourceAlbumID) {
		return false
	}
	if q.DirectoryID != "" && !slices.ContainsFunc(t.directories, func(d catalog.Directory) bool { return d.ID == q.DirectoryID }) {
		return false
	}
	if q.ArtistID != "" && !slices.ContainsFunc(t.Artists, func(name string) bool { return artistID(owner, t.ProviderID, name) == q.ArtistID }) {
		return false
	}
	if len(q.Genres) > 0 && !slices.Contains(q.Genres, strings.ToLower(strings.TrimSpace(catalogText(t.Genre)))) || len(q.Years) > 0 && (t.Year == nil || !slices.Contains(q.Years, *t.Year)) || len(q.SampleRatesHz) > 0 && (t.SampleRateHz == nil || !slices.Contains(q.SampleRatesHz, *t.SampleRateHz)) {
		return false
	}
	if q.MinBitrateBps != nil && (t.BitrateBps == nil || *t.BitrateBps < *q.MinBitrateBps) || q.MaxBitrateBps != nil && (t.BitrateBps == nil || *t.BitrateBps > *q.MaxBitrateBps) {
		return false
	}
	for _, field := range q.UnknownFields {
		if !catalogUnknown(t, field) {
			return false
		}
	}
	return true
}
func catalogUnknown(t catalogTrack, field string) bool {
	switch field {
	case "artist", "album", "genre":
		return len(catalogCategoryNames(t, field)) == 0
	case "year":
		return t.Year == nil
	case "sampleratehz", "sampleRateHz":
		return t.SampleRateHz == nil
	case "bitrate":
		return t.BitrateBps == nil
	case "format":
		return catalogFormat(t) == ""
	}
	return false
}

func catalogArtists(owner string, tracks []catalogTrack) []catalog.Artist {
	items := map[string]*catalog.Artist{}
	albums := map[string]map[string]bool{}
	for _, t := range tracks {
		seen := map[string]bool{}
		for _, name := range t.Artists {
			if strings.TrimSpace(name) == "" || seen[name] {
				continue
			}
			seen[name] = true
			id := artistID(owner, t.ProviderID, name)
			if items[id] == nil {
				items[id] = &catalog.Artist{ID: id, ProviderInstanceID: t.ProviderID, Name: name, IdentityKind: "localCredit"}
				albums[id] = map[string]bool{}
			}
			items[id].TrackCount++
			for _, album := range t.albumIDs {
				albums[id][album] = true
			}
		}
	}
	result := []catalog.Artist{}
	for id, a := range items {
		a.AlbumCount = len(albums[id])
		result = append(result, *a)
	}
	return result
}

type catalogResult struct {
	id, name string
	data     any
	number   *int64
}

func catalogResults(ctx context.Context, tx *sql.Tx, owner string, data catalogData, q catalog.Query) ([]json.RawMessage, error) {
	var categories catalogCategoryIndex
	if q.Type == "categories" || q.CategoryID != "" {
		var err error
		categories, err = prepareCatalogCategories(ctx, owner, data, q)
		if err != nil {
			return nil, err
		}
	}
	// 分类索引已经构建，后续只需保留命中项。复用本次查询的切片，避免复制整个曲库。
	tracks := data.tracks[:0]
	for _, t := range data.tracks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if catalogTrackFilter(owner, t, q) && (q.CategoryID == "" || slices.Contains(categories.members[t.ID], q.CategoryID)) {
			tracks = append(tracks, t)
		}
	}
	items := []catalogResult{}
	switch q.Type {
	case "categories":
		var err error
		items, err = catalogCategoryResults(ctx, categories, tracks, q)
		if err != nil {
			return nil, err
		}
	case "tracks":
		if q.CategoryKind == "folder" {
			if err := populateCatalogMusicRelations(ctx, tx, owner, tracks); err != nil {
				return nil, err
			}
		}
		for i := range tracks {
			t := &tracks[i]
			if catalogTrackMatches(t, q.Q) {
				items = append(items, catalogTrackResult(t, q.Sort))
			}
		}
	case "artists":
		for _, a := range catalogArtists(owner, tracks) {
			if (q.ArtistID == "" || a.ID == q.ArtistID) && catalogMatches(a.Name, q.Q) {
				items = append(items, catalogResult{id: a.ID, name: a.Name, data: a})
			}
		}
	case "albums":
		selected := map[string]bool{}
		for _, t := range tracks {
			for _, id := range t.albumIDs {
				selected[id] = true
			}
		}
		filterMembers := q.RootID != "" || q.DirectoryID != "" || q.ArtistID != "" || q.Format != "" || len(q.Formats) > 0 || len(q.Genres) > 0 || len(q.Years) > 0 || len(q.SampleRatesHz) > 0 || len(q.Availability) > 0 || len(q.UnknownFields) > 0 || q.FavoriteOnly || q.AvailableOnly || q.MinBitrateBps != nil || q.MaxBitrateBps != nil
		for _, a := range data.albums {
			if (q.SourceAlbumID == "" || a.ID == q.SourceAlbumID) && (!filterMembers || selected[a.ID]) && catalogMatches(a.Name+" "+strings.Join(a.Artists, " "), q.Q) {
				items = append(items, catalogResult{id: a.ID, name: a.Name, data: a})
			}
		}
	}
	if len(items) > catalog.MaxItems {
		return nil, domain.Fail("RATE_LIMITED", "Catalog result count exceeds its resource budget")
	}
	// 署名拼接与大小写转换按结果各做一次，排序比较只读取已准备好的键。
	for i := range items {
		items[i].name = strings.ToLower(items[i].name)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		comparison := compareCatalogKeys(a, b)
		if comparison == 0 {
			return a.id < b.id
		}
		if q.Order == "desc" {
			return comparison > 0
		}
		return comparison < 0
	})
	result := make([]json.RawMessage, 0, len(items))
	bytes := 0
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(item.data)
		if err != nil {
			return nil, err
		}
		bytes += len(raw)
		if bytes > catalog.MaxSnapshotBytes {
			return nil, domain.Fail("RATE_LIMITED", "Catalog result bytes exceed their resource budget")
		}
		result = append(result, raw)
	}
	return result, nil
}

func catalogTrackResult(track *catalogTrack, field string) catalogResult {
	item := catalogResult{id: track.ID, data: &track.Track}
	switch field {
	case "duration":
		item.number = track.DurationMs
	case "bitrate":
		item.number = track.BitrateBps
	case "title":
		item.name = catalogText(track.Title)
	case "artist":
		item.name = strings.Join(track.Artists, " ")
	case "album":
		item.name = catalogText(track.Album)
	default:
		item.name = track.DisplayName
	}
	return item
}

func compareCatalogKeys(a, b catalogResult) int {
	if a.number == nil && b.number == nil {
		return strings.Compare(a.name, b.name)
	}
	if a.number == nil {
		return 1
	}
	if b.number == nil {
		return -1
	}
	return cmp.Compare(*a.number, *b.number)
}
