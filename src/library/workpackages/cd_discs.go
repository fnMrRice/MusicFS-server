package workpackages

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

var numberedDisc = regexp.MustCompile(`(?i)(?:disc|disk|cd)[ _.-]*0*([1-9][0-9]{0,2})[\]) ]*$`)
var formatDir = regexp.MustCompile(`(?i)^\[?(?:flac|wav|mp3|m4a|alac|aac|ogg|opus|ape|aiff|wv)(?:[ _-]+[0-9.]+(?:kbps|khz|bit))*\]?$`)

func discNumber(name string) int {
	dir := path.Dir(name)
	for dir != "." && dir != "/" {
		if match := numberedDisc.FindStringSubmatch(path.Base(dir)); match != nil {
			n, _ := strconv.Atoi(match[1])
			return n
		}
		dir = path.Dir(dir)
	}
	return 0
}

// 去掉编码目录和扩展名，保留其他子目录，避免把特典或不同混音合并。
func editionKey(name string) string {
	var components []string
	for _, part := range strings.Split(path.Dir(name), "/") {
		if part != "." && !formatDir.MatchString(part) && !numberedDisc.MatchString(part) {
			components = append(components, part)
		}
	}
	return strings.ToLower(path.Join(strings.Join(components, "/"), strings.TrimSuffix(path.Base(name), path.Ext(name))))
}

// 同一份 CUE 可跨多个子目录引用音频，按实际 FILE 路径分组。
func splitSheet(sheet discSheet) map[int]discSheet {
	parts := map[int]discSheet{}
	for _, t := range sheet.sheet.Tracks {
		n := discNumber(sheet.path)
		if n == 0 {
			n = discNumber(path.Join(path.Dir(sheet.path), sheet.sheet.Files[t.FileIndex].Path))
		}
		part, ok := parts[n]
		if !ok {
			part = sheet
			part.sheet.Tracks = nil
		}
		part.sheet.Tracks = append(part.sheet.Tracks, t)
		parts[n] = part
	}
	return parts
}

// 未编号的文件和多份 CUE 重复使用的曲号按排列顺序补入空号，已明确的曲号优先。
func assignTrackNumbers(tracks []works.DiscTrack) {
	used := map[int]bool{}
	for i, track := range tracks {
		if used[track.Number] {
			tracks[i].Number = 0
		}
		used[track.Number] = true
	}
	next := 1
	for i := range tracks {
		if tracks[i].Number != 0 {
			continue
		}
		for used[next] {
			next++
		}
		tracks[i].Number = next
		next++
	}
}

// 同一文件承载多个 CUE 区间时没有独立可播音频，不将整轨误绑到某一首。
func sheetTracks(sheet discSheet, files map[string]bool, versions cdVersions) []works.DiscTrack {
	name := func(t cuesheet.Track) string {
		return path.Join(path.Dir(sheet.path), sheet.sheet.Files[t.FileIndex].Path)
	}
	counts := map[discFile]int{}
	for _, t := range sheet.sheet.Tracks {
		counts[sourceKey(name(t))]++
	}
	tracks := make([]works.DiscTrack, 0, len(sheet.sheet.Tracks))
	for _, t := range sheet.sheet.Tracks {
		track := works.DiscTrack{Number: t.Number, Title: draftLine(t.Title)}
		if track.Title == "" {
			track.Title = fmt.Sprintf("Track %02d", t.Number)
		}
		source := name(t)
		key := sourceKey(source)
		if counts[key] == 1 {
			if files[source] {
				track.Source = source
			} else {
				track.Source = versions.first(key)
			}
		}
		tracks = append(tracks, track)
	}
	return tracks
}

func (draft *CDAlbumDraft) arrangeDiscs(sheets []discSheet, audio []library.PackageEntry) (bool, error) {
	type disc struct {
		sheets     []discSheet
		files      []library.PackageEntry
		seenSheets map[string]bool
	}
	discs := map[int]*disc{}
	get := func(n int) *disc {
		if discs[n] == nil {
			discs[n] = &disc{seenSheets: map[string]bool{}}
		}
		return discs[n]
	}
	slices.SortStableFunc(audio, func(a, b library.PackageEntry) int {
		if d := discNumber(a.Path) - discNumber(b.Path); d != 0 {
			return d
		}
		if c := contenttype.CompareNames(a.Name, b.Name); c != 0 {
			return c
		}
		return contenttype.CompareNames(a.Path, b.Path)
	})
	files := make(map[string]bool, len(audio))
	versions := cdVersions{}
	for _, file := range audio {
		files[file.Path] = true
		key := sourceKey(file.Path)
		if versions[key] == nil {
			d := get(key.disc)
			d.files = append(d.files, file)
		}
		versions.add(key, file.Path)
	}
	slices.SortStableFunc(sheets, func(a, b discSheet) int { return contenttype.CompareNames(a.path, b.path) })
	for _, sheet := range sheets {
		key := editionKey(sheet.path)
		for n, part := range splitSheet(sheet) {
			d := get(n)
			if !d.seenSheets[key] {
				d.sheets = append(d.sheets, part)
				d.seenSheets[key] = true
			}
		}
	}
	if len(discs) > works.MaxDiscs {
		return false, domain.Fail("LIMIT_EXCEEDED", "Too many CD discs")
	}
	if len(discs) == 1 && discs[0] != nil {
		if n := discNumber(path.Join(draft.Title, "track")); n > 0 {
			discs[n] = discs[0]
			delete(discs, 0)
		}
	}
	var numbers []int
	for n := range discs {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	var sections []string
	seen := map[string]bool{}
	for _, n := range numbers {
		d := discs[n]
		part := CDAlbumDraft{}
		item := works.AlbumDisc{Number: n, Tracks: []works.DiscTrack{}}
		if len(d.sheets) > 0 {
			for _, sheet := range d.sheets {
				for _, track := range sheetTracks(sheet, files, versions) {
					if track.Source != "" && seen[track.Source] {
						continue
					}
					seen[track.Source] = true
					item.Tracks = append(item.Tracks, track)
				}
			}
		} else {
			for _, file := range d.files {
				number, composer, title := filenameTrack(file.Name)
				index, _ := strconv.Atoi(number)
				if title != "" {
					item.Tracks = append(item.Tracks, works.DiscTrack{Number: index, Composer: composer, Title: title, Source: file.Path})
				}
			}
		}
		if len(item.Tracks) > works.MaxDiscTracks {
			return false, domain.Fail("LIMIT_EXCEEDED", "Too many tracks on a CD disc")
		}
		if len(item.Tracks) > 0 {
			assignTrackNumbers(item.Tracks)
			draft.Discs = append(draft.Discs, item)
		}
		part.applySheets(d.sheets)
		if len(d.sheets) == 0 {
			part.applyFilenames(d.files)
		}
		if len(numbers) == 1 && part.Title != "" {
			draft.Title = part.Title
		}
		for _, credit := range part.Credits {
			if len(draft.Credits) < works.MaxCredits && !slices.Contains(draft.Credits, credit) {
				draft.Credits = append(draft.Credits, credit)
			}
		}
		if part.Description != "" {
			if n > 0 {
				part.Description = fmt.Sprintf("Disc %d\n%s", n, part.Description)
			}
			sections = append(sections, part.Description)
		}
	}
	text := []rune(strings.Join(sections, "\n\n"))
	draft.Description = string(text[:min(len(text), works.MaxDescriptionLength)])
	return len(numbers) > 1, nil
}
