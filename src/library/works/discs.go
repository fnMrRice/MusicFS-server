package works

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

const (
	MaxDiscPayload = 6 << 20
	MaxDiscs       = 99
	MaxDiscTracks  = 999
)

// 保留用户排列及未编号碟（0）。独立音轨只引用包内相对路径，整轨 CUE 不绑定独立音源。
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
	seen, sources := map[int]bool{}, map[string]bool{}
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
			if t.Source != "" {
				if sources[t.Source] || len(t.Source) > 4096 || !pluginproto.ValidScanPath(t.Source) || strings.IndexFunc(t.Source, unicode.IsControl) >= 0 {
					return nil, invalid
				}
				sources[t.Source] = true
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
	return result, nil
}
