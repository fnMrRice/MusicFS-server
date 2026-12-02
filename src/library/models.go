package library

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
	"github.com/fnMrRice/MusicFS-server/src/metadata/identification"
	"github.com/fnMrRice/MusicFS-server/src/playback/onlinecache"
)

type Track struct {
	Downloaded          bool                  `json:"downloaded"`
	DownloadVersions    []onlinecache.Version `json:"downloadVersions,omitempty"`
	ID                  string                `json:"sourceTrackId"`
	ProviderID          string                `json:"providerInstanceId"`
	DisplayName         string                `json:"displayName"`
	Title               *string               `json:"title"`
	Artists             []string              `json:"artists"`
	Composers           []string              `json:"composers,omitempty"`
	Album               *string               `json:"album"`
	AlbumNames          []string              `json:"albumNames,omitempty"`
	CoverObjectID       *string               `json:"coverObjectId"`
	OnlineCoverPath     string                `json:"onlineCoverPath,omitempty"`
	Genre               *string               `json:"genre"`
	Year                *int64                `json:"year"`
	SampleRateHz        *int64                `json:"sampleRateHz"`
	DurationMs          *int64                `json:"durationMs"`
	Codec               *string               `json:"codec"`
	Container           *string               `json:"container"`
	BitrateBps          *int64                `json:"bitrateBps"`
	Availability        string                `json:"availability"`
	AssetID             string                `json:"assetId"`
	Asset               *identification.Asset `json:"asset"`
	RecordingID         *string               `json:"recordingId"`
	ManualSourceTrackID *string               `json:"manualSourceTrackId"`
	Versions            []Track               `json:"versions,omitempty"`
	Owner               string                `json:"-"`
	ExternalID          string                `json:"-"`
	RootID              string                `json:"-"`
	Path                string                `json:"-"`
	Version             string                `json:"-"`
	MIME                string                `json:"-"`
	Size                int64                 `json:"-"`
	ProviderCoverURL    string                `json:"-"`

	// 原始音源已核实的发行编号，供导入和后续重扫使用。
	AlbumRelease *audiotypes.AlbumRelease `json:"albumRelease,omitempty"`
}
type Provider struct {
	SourceType    string                      `json:"sourceType,omitempty"`
	ID            string                      `json:"id"`
	Name          string                      `json:"name"`
	Plugin        *pluginproto.PluginIdentity `json:"plugin,omitempty"`
	Capabilities  []string                    `json:"capabilities"`
	Availability  string                      `json:"availability"`
	AccountState  string                      `json:"accountState"`
	ScanState     string                      `json:"scanState"`
	Configuration *pluginproto.Configuration  `json:"configuration"`
	Roots         []ProviderRoot              `json:"roots"`
}
type ProviderRoot struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	WriteBack *RootWriteBack `json:"writeBack,omitempty"`
}
type RootWriteBack struct {
	Inspect       func() RootWriteBack `json:"-"`
	BoundPath     string               `json:"-"`
	BoundIdentity string               `json:"-"`
	Enabled       bool                 `json:"enabled"`
	Available     bool                 `json:"available"`
	Formats       []string             `json:"formats"`
	Fields        []string             `json:"fields"`
	Replacement   string               `json:"replacement"`
}
type Page struct {
	Items            []Track `json:"items"`
	NextCursor       *string `json:"nextCursor"`
	LibraryRevision  string  `json:"libraryRevision"`
	MatchingRevision *int64  `json:"matchingRevision,omitempty"`
}
type Observation struct {
	pluginproto.Observation
	AlbumRelease        *audiotypes.AlbumRelease `json:"albumRelease,omitempty"`
	NetEaseID           string                   `json:"neteaseId,omitempty"`
	NetEaseIDConflict   bool                     `json:"neteaseIdConflict,omitempty"`
	Container           *string
	Title               *string
	Artists             []string
	Composers           []string
	Album               *string
	AlbumNames          []string
	Genre               *string
	Year                *int64
	SampleRateHz        *int64
	Evidence            []identification.Evidence
	ProviderObservation *pluginproto.Observation
	ProbeStatus         string
}
type Repository interface {
	Publish(context.Context, jobs.Job, ScanPublication) error
	ListTracks(context.Context, string, string, string, int) (Page, error)
	FindTrack(context.Context, string, string) (Track, error)
	RootStatistics(context.Context, string, string) (RootStatistics, error)
	ProviderScanState(context.Context, string, string) string
}
