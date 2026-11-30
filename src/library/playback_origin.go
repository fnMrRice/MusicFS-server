package library

import (
	"strings"
	"unicode/utf8"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// PlaybackOrigin 记录曲目加入播放队列时所在的页面，独立于最终播放的音源。
type PlaybackOrigin struct {
	Kind               string `json:"kind"`
	ID                 string `json:"id,omitempty"`
	Name               string `json:"name,omitempty"`
	Query              string `json:"query,omitempty"`
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
	PlatformID         string `json:"platformId,omitempty"`
}

func (o *PlaybackOrigin) Validate() error {
	if o == nil {
		return nil
	}
	switch o.Kind {
	case "playlist", "album", "artist", "search", "library", "queue", "recommendation", "favorites", "recent", "folder":
	default:
		return domain.Fail("INVALID_ARGUMENT", "Unknown playback origin kind")
	}
	valid := func(value string, limit int) bool {
		return !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= limit
	}
	if !valid(o.ID, 512) || !valid(o.Name, 512) || !valid(o.Query, 256) ||
		!valid(o.ProviderInstanceID, 128) || !valid(o.PlatformID, 256) {
		return domain.Fail("INVALID_ARGUMENT", "Invalid playback origin field")
	}
	return nil
}
