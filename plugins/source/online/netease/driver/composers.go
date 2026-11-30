package driver

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

var composerLabel = regexp.MustCompile(`(?i)^(?:作曲|作[詞词][、/・]?作曲|[詞词]曲|作[・/]?[編编]曲|composers?|composed by|music by)\s*[:：]\s*(.+)$`)

// TrackComposers 按歌曲编号读取原文歌词中的作曲署名，不把演唱、作词或编曲人作为作曲者。
func (c *Client) TrackComposers(ctx context.Context, id string) (online.TrackComposerCredits, error) {
	if !numericID.MatchString(id) {
		return online.TrackComposerCredits{}, fault.Fail("INVALID_ARGUMENT", "Invalid track identity")
	}
	if err := c.WaitForMetadata(ctx); err != nil {
		return online.TrackComposerCredits{}, err
	}
	var response struct {
		Code                 *int
		Nolyric, Uncollected bool
		Lrc                  struct{ Lyric string }
	}
	if err := c.Get(ctx, "/api/song/lyric", url.Values{"id": {id}, "lv": {"-1"}}, &response); err != nil {
		return online.TrackComposerCredits{}, err
	}
	if response.Code == nil {
		return online.TrackComposerCredits{}, upstreamInvalid()
	}
	if err := c.BusinessError(*response.Code, 200); err != nil {
		return online.TrackComposerCredits{}, err
	}
	credits := online.TrackComposerCredits{TrackID: id, Composers: []string{}}
	if response.Nolyric || response.Uncollected {
		return credits, nil
	}
	seen := map[string]bool{}
	for raw := range strings.SplitSeq(strings.TrimPrefix(response.Lrc.Lyric, "\ufeff"), "\n") {
		match := composerLabel.FindStringSubmatch(online.NeteaseLyricLine(raw))
		if match == nil || strings.ContainsAny(match[1], ":：") {
			continue
		}
		for name := range audiotypes.ArtistCreditMembers(match[1]) {
			if !seen[name] {
				seen[name] = true
				credits.Composers = append(credits.Composers, name)
			}
		}
	}
	if err := credits.Validate(id); err != nil {
		return online.TrackComposerCredits{}, upstreamInvalid()
	}
	return credits, nil
}
