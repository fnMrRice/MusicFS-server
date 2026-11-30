package scraper

import (
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
)

type DiscTOCTrack struct {
	Start int
	Data  bool
}

type DiscTOC struct {
	Tracks  []DiscTOCTrack
	LeadOut int
}

// ParseDiscTOC 使用 CUETools 的光盘布局格式。各轨以十进制起始扇区表示，数据轨有负号标记，末项为整碟终点。
func ParseDiscTOC(raw string) (DiscTOC, error) {
	invalid := fault.Fail("INVALID_ARGUMENT", "Invalid CD table of contents")
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 100 {
		return DiscTOC{}, invalid
	}
	var toc DiscTOC
	previous := -1
	audioSeen, audioEnded := false, false
	for index, part := range parts {
		digits, data := strings.CutPrefix(part, "-")
		start, err := strconv.ParseUint(digits, 10, 31)
		if err != nil || strconv.FormatUint(start, 10) != digits || int(start) <= previous {
			return DiscTOC{}, invalid
		}
		previous = int(start)
		if index == len(parts)-1 {
			if data || !audioSeen {
				return DiscTOC{}, invalid
			}
			toc.LeadOut = int(start)
			break
		}
		if data && audioSeen {
			audioEnded = true
		}
		if !data {
			if audioEnded {
				return DiscTOC{}, invalid
			}
			audioSeen = true
		}
		toc.Tracks = append(toc.Tracks, DiscTOCTrack{Start: int(start), Data: data})
	}
	return toc, nil
}
