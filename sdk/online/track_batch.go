package online

import (
	"cmp"
	"slices"
	"time"
)

type TrackLookup struct {
	ExternalID string  `json:"externalId"`
	Track      *Track  `json:"track"`
	ErrorCode  *string `json:"errorCode"`
}

type TrackBatch struct {
	Items []TrackLookup `json:"items"`
}

type PlaylistTracksRequest struct {
	ExternalID string `json:"externalId"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
	Order      string `json:"order,omitempty"`
}

const AddedDescending = "addedDesc"

func (r PlaylistTracksRequest) ValidOrder() bool { return r.Order == "" || r.Order == AddedDescending }

// OrderedEntries 在切页前排列整张歌单。相同或未知的添加时间维持原序，
// 保留原 Position 以便读取对应的元数据，不修改同步、发布所用的观察。
func (r PlaylistTracksRequest) OrderedEntries(entries []PlaylistEntry) []PlaylistEntry {
	compare := func(a, b PlaylistEntry) int { return cmp.Compare(b.AddedAtMS, a.AddedAtMS) }
	if r.Order != AddedDescending || slices.IsSortedFunc(entries, compare) {
		return entries
	}
	ordered := slices.Clone(entries)
	slices.SortStableFunc(ordered, compare)
	return ordered
}

type PlaylistTrack struct {
	Position  int                `json:"position"`
	AddedFrom *PlaylistAddedFrom `json:"addedFrom,omitempty"`
	TrackLookup
}

type PlaylistTracksPage struct {
	Playlist       Playlist        `json:"playlist"`
	Items          []PlaylistTrack `json:"items"`
	NextCursor     *string         `json:"nextCursor"`
	MetadataDigest string          `json:"metadataDigest"`
	Complete       bool            `json:"complete"`
	Consistency    string          `json:"consistency"`
	ObservedAt     time.Time       `json:"observedAt"`
}
