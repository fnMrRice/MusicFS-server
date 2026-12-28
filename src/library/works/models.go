// Package works 管理不依赖文件路径和插件运行状态的作品身份及基础资料。
package works

import (
	"context"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
)

const (
	MaxPageSize          = 100
	MaxExternalIDs       = 32
	MaxCredits           = 128
	MaxTags              = 64
	MaxTitleLength       = 256
	MaxDescriptionLength = 16384
)

type ExternalID struct {
	Namespace string `json:"namespace"`
	Value     string `json:"value"`
}

type Credit struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

type DiscTrack struct {
	Number   int               `json:"number"`
	Composer string            `json:"composer"`
	Title    string            `json:"title"`
	Source   string            `json:"source,omitempty"`
	Cue      *cuesheet.Segment `json:"cue,omitempty"`
}

type AlbumDisc struct {
	Number     int         `json:"number"`
	Tracks     []DiscTrack `json:"tracks"`
	CoverImage string      `json:"coverImage,omitempty"`
}

type Work struct {
	Discs           []AlbumDisc  `json:"discs,omitempty"`
	ID              string       `json:"workId"`
	Owner           string       `json:"-"`
	ContentType     string       `json:"contentType"`
	ShowInTrackList bool         `json:"showInTrackList"`
	Title           string       `json:"title"`
	CoverPath       string       `json:"coverPath,omitempty"`
	DiscTOC         string       `json:"discToc,omitempty"`
	Description     string       `json:"description"`
	ExternalIDs     []ExternalID `json:"externalIds"`
	Credits         []Credit     `json:"credits"`
	Tags            []string     `json:"tags"`
	Revision        int64        `json:"revision"`
	CreatedAt       time.Time    `json:"createdAt"`
	UpdatedAt       time.Time    `json:"updatedAt"`
}

type CreateRequest struct {
	Discs           []AlbumDisc  `json:"discs,omitempty"`
	ContentType     string       `json:"contentType"`
	CoverImage      string       `json:"coverImage,omitempty"`
	CoverURL        string       `json:"coverUrl,omitempty"`
	DiscTOC         string       `json:"discToc,omitempty"`
	ShowInTrackList bool         `json:"showInTrackList,omitempty"`
	Title           string       `json:"title"`
	Description     string       `json:"description"`
	ExternalIDs     []ExternalID `json:"externalIds"`
	Credits         []Credit     `json:"credits"`
	Tags            []string     `json:"tags"`
}

// UpdateRequest 中省略 Discs 保留现有分碟，显式空数组清空。两者必须产生不同的幂等摘要。
type UpdateRequest struct {
	Discs            []AlbumDisc  `json:"discs,omitzero"`
	ExpectedRevision int64        `json:"expectedRevision"`
	ShowInTrackList  bool         `json:"showInTrackList,omitempty"`
	Title            string       `json:"title"`
	Description      string       `json:"description"`
	ExternalIDs      []ExternalID `json:"externalIds"`
	Credits          []Credit     `json:"credits"`
	Tags             []string     `json:"tags"`
}

type Query struct {
	ContentType string `json:"contentType"`
	PackageKind string `json:"packageKind"`
	Q           string `json:"q"`
	Tag         string `json:"tag"`
	Credit      string `json:"credit"`
	After       string `json:"after"`
	Limit       int    `json:"limit"`
}

type Repository interface {
	DeleteWork(context.Context, string, string) error
	PurgeDeletedWorks(context.Context, string) (int64, error)
	WorkCover(context.Context, string, string) ([]byte, string, error)
	WorkScrapedFields(context.Context, string, string) ([]ScrapedField, error)
	SelectWorkScrapedField(context.Context, string, string, int64, ScrapedField, string) (int64, error)
	CreateWork(context.Context, string, CreateRequest, string) (Work, error)
	UpdateWork(context.Context, string, string, UpdateRequest, string) (Work, error)
	Work(context.Context, string, string) (Work, error)
	Works(context.Context, string, Query) ([]Work, error)
}
