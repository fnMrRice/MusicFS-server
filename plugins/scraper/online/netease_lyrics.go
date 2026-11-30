package online

import (
	"regexp"
	"strings"

	sdkonline "github.com/fnMrRice/MusicFS-server/sdk/online"
)

const neteaseInstrumentalNotice = "纯音乐，请欣赏"

var neteaseLRCMetadata = regexp.MustCompile(`(?i)^(?:\[(?:ar|al|ti|au|by|offset|length|re|ve):[^\]]*\]\s*)+$`)
var neteaseLyricCredit = regexp.MustCompile(`^(?:作词|作曲|编曲|制作人)\s*[:：]`)

// 仅当整份正文都是纯音乐提示时跳过候选。其他歌词按上游原文交付。
func neteaseInstrumentalLyrics(lyrics string) bool {
	found := false
	for raw := range strings.SplitSeq(strings.TrimPrefix(lyrics, "\ufeff"), "\n") {
		line := sdkonline.NeteaseLyricLine(raw)
		if line == "" || neteaseLRCMetadata.MatchString(line) {
			continue
		}
		if neteaseLyricCredit.MatchString(line) {
			continue
		}
		if line != neteaseInstrumentalNotice {
			return false
		}
		found = true
	}
	return found
}
