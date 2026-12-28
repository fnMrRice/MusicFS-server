package api

import (
	"bytes"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

type workDiscsInput []works.AlbumDisc

// 0 是合法的未编号碟，作曲允许为空。区分这些值与缺失字段或 null。
func (discs *workDiscsInput) UnmarshalJSON(raw []byte) error {
	var input []struct {
		Number     *int            `json:"number"`
		CoverImage json.RawMessage `json:"coverImage"`
		Tracks     []struct {
			Number   int             `json:"number"`
			Title    string          `json:"title"`
			Composer *string         `json:"composer"`
			Source   json.RawMessage `json:"source"`
			Cue      json.RawMessage `json:"cue"`
		} `json:"tracks"`
	}
	decode := json.NewDecoder(bytes.NewReader(raw))
	decode.DisallowUnknownFields()
	if err := decode.Decode(&input); err != nil || input == nil || len(input) > works.MaxDiscs {
		return invalidWorkInput()
	}
	result := make(workDiscsInput, len(input))
	for i, item := range input {
		if item.Number == nil || item.Tracks == nil || len(item.Tracks) > works.MaxDiscTracks {
			return invalidWorkInput()
		}
		disc := works.AlbumDisc{Number: *item.Number, Tracks: make([]works.DiscTrack, len(item.Tracks))}
		if item.CoverImage != nil {
			if err := json.Unmarshal(item.CoverImage, &disc.CoverImage); err != nil || disc.CoverImage == "" {
				return invalidWorkInput()
			}
		}
		for j, t := range item.Tracks {
			if t.Composer == nil {
				return invalidWorkInput()
			}
			track := works.DiscTrack{Number: t.Number, Title: t.Title, Composer: *t.Composer}
			if t.Source != nil && (t.Source[0] != '"' || json.Unmarshal(t.Source, &track.Source) != nil) {
				return invalidWorkInput()
			}
			if t.Cue != nil && (json.Unmarshal(t.Cue, &track.Cue) != nil || track.Cue == nil) {
				return invalidWorkInput()
			}
			disc.Tracks[j] = track
		}
		result[i] = disc
	}
	*discs = result
	return nil
}
