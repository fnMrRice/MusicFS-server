package online

import (
	"strings"
	"unicode/utf8"
)

// PlaylistAddedFrom 记录歌曲加入歌单时所在的页面。平台原始编号与 MusicFS 资源编号分别保存。
type PlaylistAddedFrom struct {
	Kind               string `json:"kind"`
	ID                 string `json:"id,omitempty"`
	Name               string `json:"name,omitempty"`
	Query              string `json:"query,omitempty"`
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
	PlatformID         string `json:"platformId,omitempty"`
}

func (o *PlaylistAddedFrom) Valid() bool {
	if o == nil {
		return true
	}
	switch o.Kind {
	case "playlist", "album", "artist", "search", "recommendation", "library", "queue", "favorites", "recent", "folder":
	default:
		return false
	}
	valid := func(value string, limit int) bool {
		return !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= limit
	}
	return valid(o.ID, 512) && valid(o.Name, 512) && valid(o.Query, 256) &&
		valid(o.ProviderInstanceID, 128) && valid(o.PlatformID, 256)
}
