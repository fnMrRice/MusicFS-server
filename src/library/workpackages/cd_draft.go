package workpackages

import (
	"context"
	"io"
	"path"
	"slices"
	"strings"

	scraperlocal "github.com/fnMrRice/MusicFS-server/plugins/scraper/local"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

type CDAlbumDraft struct {
	Discs       []works.AlbumDisc `json:"discs,omitempty"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Credits     []works.Credit    `json:"credits"`
	CoverImage  string            `json:"coverImage,omitempty"`
	DiscTOC     string            `json:"discToc,omitempty"`
}

// InspectCDAlbum 只读查验选定目录的附件，确认创建前不记录作品、曲目或文件包。
func (s *Service) InspectCDAlbum(ctx context.Context, owner string, input Selection) (CDAlbumDraft, error) {
	var draft CDAlbumDraft
	if input.Kind != "cd_dump" {
		return draft, domain.Fail("INVALID_ARGUMENT", "CD album inspection requires a CD dump")
	}
	if err := s.validateSource(owner, "cd_album", input); err != nil {
		return draft, err
	}
	end, err := s.begin()
	if err != nil {
		return draft, err
	}
	defer end()
	// 多份 CUE 即使超过读取上限，也不能按单碟推断日志的曲目布局。
	sheetCount := 0
	wantFile := func(name string, size int64) bool {
		base := path.Base(name)
		switch strings.ToLower(path.Ext(base)) {
		case ".mp3", ".flac", ".wav", ".wave", ".m4a", ".mp4", ".ogg", ".opus", ".aac", ".ape", ".aif", ".aiff", ".alac", ".wv", ".wma", ".dsf", ".dff", ".ncm":
			return true
		case ".cue":
			sheetCount++
			return size <= cuesheet.MaxSheetBytes
		case ".log":
			return size <= cuesheet.MaxSheetBytes
		}
		return coverCandidate(base, size)
	}
	entries, err := s.library.PackageMetadataEntries(ctx, owner, input.ProviderID, input.RootID, input.Path, wantFile)
	if err != nil {
		return draft, err
	}
	read := func(entry library.PackageEntry) ([]byte, error) {
		reader, closeFile, err := s.library.PackageSourceOpen(ctx, owner, input.ProviderID, input.RootID, entry.SourcePath, entry.Version)
		if err != nil {
			return nil, err
		}
		defer closeFile()
		data, err := io.ReadAll(io.NewSectionReader(reader, 0, entry.SizeBytes))
		if err != nil || int64(len(data)) != entry.SizeBytes || reader.Validate() != nil {
			return nil, domain.Fail("RESOURCE_CHANGED", "CD album source changed during inspection")
		}
		return data, nil
	}
	var sheets []discSheet
	var layouts []string
	var covers, audio []library.PackageEntry
	var textBytes int64
	draft.Credits = []works.Credit{}
	for _, entry := range entries {
		if entry.Path == "." {
			draft.Title = draftLine(entry.Name)
		}
		if entry.Kind == "directory" {
			continue
		}
		if entry.Kind == "audio" {
			audio = append(audio, entry)
			continue
		}
		ext := strings.ToLower(path.Ext(entry.Name))
		switch ext {
		case ".cue", ".log":
			if entry.SizeBytes > cuesheet.MaxSheetBytes {
				continue
			}
			textBytes += entry.SizeBytes
			if textBytes > 8<<20 {
				return CDAlbumDraft{}, domain.Fail("LIMIT_EXCEEDED", "CD album metadata exceeds the inspection limit")
			}
			data, err := read(entry)
			if err != nil {
				return CDAlbumDraft{}, err
			}
			text := cdText(data)
			if ext == ".cue" {
				if sheet, err := cuesheet.Parse(text); err == nil {
					sheets = append(sheets, discSheet{entry.Path, sheet})
				}
			} else if toc := eacLogTOC(text); toc != "" && !slices.Contains(layouts, toc) {
				layouts = append(layouts, toc)
			}
		default:
			if coverCandidate(entry.Name, entry.SizeBytes) {
				covers = append(covers, entry)
			}
		}
	}
	multiDisc, err := draft.arrangeDiscs(sheets, audio)
	if err != nil {
		return CDAlbumDraft{}, err
	}
	if !multiDisc && sheetCount <= 1 && len(layouts) == 1 && (len(sheets) == 0 || len(sheets[0].sheet.Tracks) == strings.Count(layouts[0], ":")) {
		draft.DiscTOC = layouts[0]
	}
	slices.SortStableFunc(covers, compareCovers)
	// 常见封面和旧命名分开尝试，中间优先使用音频内嵌封面。
	split := len(covers)
	for i, file := range covers {
		if coverRank(file.Name) > 2 {
			split = i
			break
		}
	}
	albumCovers := coversForDisc(covers[:split], 0)
	draft.CoverImage, err = findCover(ctx, albumCovers, read)
	if err != nil {
		return CDAlbumDraft{}, err
	}
	if draft.CoverImage == "" && len(draft.Discs) > 0 {
		first := max(1, draft.Discs[0].Number)
		draft.CoverImage, err = findCover(ctx, coversForDisc(covers[:split], first), read)
		if err != nil {
			return CDAlbumDraft{}, err
		}
	}
	embedded := func(first library.PackageEntry) (string, error) {
		reader, closeFile, err := s.library.PackageSourceOpen(ctx, owner, input.ProviderID, input.RootID, first.SourcePath, first.Version)
		if err != nil {
			return "", err
		}
		defer closeFile()
		image := cdCover(ctx, scraperlocal.EmbeddedArtwork(ctx, reader, first.SizeBytes))
		if err := reader.Validate(); err != nil {
			return "", err
		}
		return image, nil
	}
	if draft.CoverImage == "" && len(audio) > 0 {
		draft.CoverImage, err = embedded(audio[0])
		if err != nil {
			return CDAlbumDraft{}, err
		}
	}
	if draft.CoverImage == "" {
		draft.CoverImage, err = findCover(ctx, coversForDisc(covers[split:], 0), read)
		if err != nil {
			return CDAlbumDraft{}, err
		}
	}
	err = draft.discCovers(ctx, covers[:split], covers[split:], audio, read, embedded)
	if err != nil {
		return CDAlbumDraft{}, err
	}
	return draft, ctx.Err()
}
