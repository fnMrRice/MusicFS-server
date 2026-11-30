package workpackages

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

func cdText(data []byte) string {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		if utf8.Valid(data) {
			return strings.TrimPrefix(string(data), "\ufeff")
		}
		return ""
	}
	if len(data)%2 != 0 {
		return ""
	}
	units := make([]uint16, (len(data)-2)/2)
	for i := range units {
		units[i] = order.Uint16(data[2+i*2:])
	}
	return string(utf16.Decode(units))
}

type discSheet struct {
	path  string
	sheet cuesheet.Sheet
}

func draftLine(text string) string {
	text = strings.TrimSpace(text)
	if strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return ""
	}
	runes := []rune(text)
	return string(runes[:min(len(runes), works.MaxTitleLength)])
}

func (draft *CDAlbumDraft) applySheets(sheets []discSheet) {
	var titles, sections []string
	for _, disc := range sheets {
		if title := draftLine(disc.sheet.Title); title != "" && !slices.Contains(titles, title) {
			titles = append(titles, title)
		}
		artist := works.Credit{Role: "artist", Name: draftLine(disc.sheet.Performer)}
		if artist.Name != "" && len(draft.Credits) < works.MaxCredits && !slices.Contains(draft.Credits, artist) {
			draft.Credits = append(draft.Credits, artist)
		}
		var tracks []string
		for _, track := range disc.sheet.Tracks {
			title := draftLine(track.Title)
			if title != "" {
				tracks = append(tracks, fmt.Sprintf("%02d. %s", track.Number, title))
			}
		}
		if len(tracks) == 0 {
			continue
		}
		if len(sheets) > 1 {
			name := strings.TrimSuffix(disc.path, path.Ext(disc.path))
			tracks = append([]string{name}, tracks...)
		}
		sections = append(sections, strings.Join(tracks, "\n"))
	}
	if len(titles) == 1 {
		draft.Title = titles[0]
	}
	runes := []rune(strings.Join(sections, "\n\n"))
	draft.Description = string(runes[:min(len(runes), works.MaxDescriptionLength)])
}

// EAC 的扇区表直接给出起止值（末扇区含在轨内），仅使用连续且能用两列时长互相核验的完整记录。
func eacLogTOC(text string) string {
	if !strings.Contains(strings.ToLower(text), "exact audio copy") {
		return ""
	}
	var starts []string
	leadOut := 0
	for _, line := range strings.Split(text, "\n") {
		columns := strings.Split(line, "|")
		if len(columns) != 5 {
			continue
		}
		number, err := strconv.Atoi(strings.TrimSpace(columns[0]))
		if err != nil {
			continue
		}
		start, startErr := strconv.Atoi(strings.TrimSpace(columns[3]))
		end, endErr := strconv.Atoi(strings.TrimSpace(columns[4]))
		if number != len(starts)+1 || number > 99 || startErr != nil || endErr != nil || start < 0 || end > 450_000 || end < start ||
			len(starts) > 0 && start != leadOut || start != cdTimeFrames(columns[1]) || end-start+1 != cdTimeFrames(columns[2]) {
			return ""
		}
		starts = append(starts, strconv.Itoa(start))
		leadOut = end + 1
	}
	if len(starts) == 0 {
		return ""
	}
	value := strings.Join(append(starts, strconv.Itoa(leadOut)), ":")
	if _, err := scraper.ParseDiscTOC(value); err != nil {
		return ""
	}
	return value
}

func cdTimeFrames(raw string) int {
	text := strings.TrimSpace(raw)
	minutes, rest, found := strings.Cut(text, ":")
	seconds, frames, split := strings.Cut(rest, ".")
	if !found || !split || len(seconds) != 2 || len(frames) != 2 {
		return -1
	}
	m, e1 := strconv.Atoi(minutes)
	s, e2 := strconv.Atoi(seconds)
	f, e3 := strconv.Atoi(frames)
	if e1 != nil || e2 != nil || e3 != nil || m < 0 || m > 100 || s < 0 || s > 59 || f < 0 || f > 74 {
		return -1
	}
	return (m*60+s)*75 + f
}
