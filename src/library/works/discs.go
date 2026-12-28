package works

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

const (
	MaxDiscPayload = 6 << 20
	MaxDiscs       = 99
	MaxDiscTracks  = 999
)

// 保留用户排列及未编号碟（0）。同一音频的区间在整张专辑范围内核对。
func normalizeDiscs(discs []AlbumDisc) ([]AlbumDisc, error) {
	if len(discs) == 0 {
		return slices.Clone(discs), nil
	}
	invalid := domain.Fail("INVALID_ARGUMENT", "Invalid CD disc metadata")
	if len(discs) > MaxDiscs {
		return nil, invalid
	}
	raw, err := json.Marshal(discs)
	if err != nil || len(raw) > MaxDiscPayload {
		return nil, invalid
	}
	seen := map[int]bool{}
	sources := map[string][]cuesheet.Segment{}
	result := slices.Clone(discs)
	for i, disc := range discs {
		if disc.Number < 0 || disc.Number > 999 || seen[disc.Number] || disc.Tracks == nil || len(disc.Tracks) > MaxDiscTracks {
			return nil, invalid
		}
		seen[disc.Number] = true
		if disc.CoverImage != "" {
			if err := normalizeAlbumInput(&CreateRequest{ContentType: "cd_album", CoverImage: disc.CoverImage}); err != nil {
				return nil, err
			}
		}
		numbers := map[int]bool{}
		result[i].Tracks = slices.Clone(disc.Tracks)
		for j, t := range disc.Tracks {
			if t.Number < 1 || t.Number > MaxDiscTracks || numbers[t.Number] {
				return nil, invalid
			}
			numbers[t.Number] = true
			if t.Cue != nil && (t.Source == "" || !t.Cue.Valid()) {
				return nil, invalid
			}
			if t.Source != "" {
				if len(t.Source) > 4096 || !pluginproto.ValidScanPath(t.Source) || strings.IndexFunc(t.Source, unicode.IsControl) >= 0 {
					return nil, invalid
				}
				// 未指定区间视为从第 0 帧到文件末尾，和同一路径的任何其他绑定冲突。
				var span cuesheet.Segment
				if t.Cue != nil {
					t.Cue = t.Cue.Clone()
					span = *t.Cue
				}
				sources[t.Source] = append(sources[t.Source], span)
			}
			if t.Title, err = textValue(t.Title, MaxTitleLength, true, false); err != nil {
				return nil, err
			}
			if t.Composer, err = textValue(t.Composer, MaxTitleLength, false, false); err != nil {
				return nil, err
			}
			result[i].Tracks[j] = t
		}
	}
	for _, spans := range sources {
		if len(spans) < 2 {
			continue
		}
		slices.SortFunc(spans, func(a, b cuesheet.Segment) int { return cmp.Compare(a.StartFrames, b.StartFrames) })
		for i, span := range spans[1:] {
			if end := spans[i].EndFrames; end == nil || *end > span.StartFrames {
				return nil, invalid
			}
		}
	}
	return result, nil
}
