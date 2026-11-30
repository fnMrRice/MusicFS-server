// Package scraper 定义在线资料来源的自描述契约，宿主负责选择和保存结果。
package scraper

import "context"

type Descriptor struct {
	PluginID string   `json:"pluginId"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Fields   []string `json:"fields"`
	// 仅在所有字段使用同一作品编号时声明，避免将艺人、录音或发行编号混用。
	ExternalIDNamespace string   `json:"externalIdNamespace,omitempty"`
	RequiresExternalID  bool     `json:"requiresExternalId,omitempty"`
	RequiresDiscTOC     bool     `json:"requiresDiscToc,omitempty"`
	ImageHosts          []string `json:"imageHosts,omitempty"`
	Available           bool     `json:"available"`
}

// Query 的时长单位为秒；外部编号由选中的插件和字段解释。
type Query struct {
	Title       string  `json:"title,omitempty"`
	Artist      string  `json:"artist,omitempty"`
	Album       string  `json:"album,omitempty"`
	ExternalID  string  `json:"externalId,omitempty"`
	DiscTOC     string  `json:"discToc,omitempty"`
	SourceURL   string  `json:"sourceUrl,omitempty"`
	Country     string  `json:"country,omitempty"`
	Fingerprint string  `json:"fingerprint,omitempty"`
	Duration    float64 `json:"duration,omitempty"`
}

type Track struct {
	ExternalID      string           `json:"externalId,omitempty"`
	LocalizedTitles []LocalizedTitle `json:"localizedTitles,omitempty"`
	// LocalizedArtistNames 保存整条曲目署名的不同写法，包含所有合作艺人。
	LocalizedArtistNames []LocalizedTitle `json:"localizedArtistNames,omitempty"`
	Title                string           `json:"title"`
	Artist               string           `json:"artist,omitempty"`
	// Composer 仅保存平台在这首曲目上明确标注的作曲者。
	Composer string  `json:"composer,omitempty"`
	Disc     int     `json:"disc,omitempty"`
	Number   int     `json:"number,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

// Item 使用上游稳定编号；曲目表保留来源顺序，图片保存来源引用。
type Item struct {
	ID                   string           `json:"id"`
	Title                string           `json:"title"`
	LocalizedTitles      []LocalizedTitle `json:"localizedTitles,omitempty"`
	LocalizedArtistNames []LocalizedTitle `json:"localizedArtistNames,omitempty"`
	Artist               string           `json:"artist,omitempty"`
	Album                string           `json:"album,omitempty"`
	Description          string           `json:"description,omitempty"`
	Genre                string           `json:"genre,omitempty"`
	Publisher            string           `json:"publisher,omitempty"`
	Date                 string           `json:"date,omitempty"`
	SourceURL            string           `json:"sourceUrl,omitempty"`
	ImageURL             string           `json:"imageUrl,omitempty"`
	Lyrics               string           `json:"lyrics,omitempty"`
	Format               string           `json:"format,omitempty"`
	Duration             float64          `json:"duration,omitempty"`
	Tracks               []Track          `json:"tracks,omitempty"`
}

type Plugin interface {
	Descriptor() Descriptor
	Search(context.Context, string, Query) ([]Item, error)
}

// ValidField 限定可独立选择、保存和替换的资料槽位。
func ValidField(field string) bool {
	switch field {
	case "albumDetails", "albumTracks", "artistDetails", "artistImage", "trackDetails", "recordingIdentity", "artwork", "lyrics", "workDetails":
		return true
	}
	return false
}
