package online

import "time"

// PlaylistTrackAddition 将写入限定在关联时选择的平台账号。
type PlaylistTrackAddition struct {
	AccountID  string `json:"accountId"`
	ExternalID string `json:"externalId"`
	TrackID    string `json:"trackId"`
}

// TrackComposerCredits 返回一次查询所对应的歌曲编号和明确署名的作曲者。
type TrackComposerCredits struct {
	TrackID   string   `json:"trackId"`
	Composers []string `json:"composers"`
}

func (credits TrackComposerCredits) Validate(trackID string) error {
	if credits.TrackID == "" || credits.TrackID != trackID || credits.Composers == nil || !validNames(credits.Composers) {
		return invalidResult()
	}
	return nil
}

type PlaylistsRequest struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

type PlaylistsPage struct {
	Items       []Playlist `json:"items"`
	NextCursor  *string    `json:"nextCursor"`
	Consistency string     `json:"consistency"`
	ObservedAt  time.Time  `json:"observedAt"`
}
