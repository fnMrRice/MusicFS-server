package workpackages

import (
	"context"
	scraperlocal "github.com/fnMrRice/MusicFS-server/plugins/scraper/local"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

type CDAlbumDraft struct {
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Credits     []works.Credit `json:"credits"`
	CoverImage  string         `json:"coverImage,omitempty"`
	DiscTOC     string         `json:"discToc,omitempty"`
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
		case ".jpg", ".jpeg", ".png", ".gif":
			return size <= 16<<20 && coverRank(base) >= 0
		}
		return false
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
		case ".jpg", ".jpeg", ".png", ".gif":
			if entry.SizeBytes <= 16<<20 && coverRank(entry.Name) >= 0 {
				covers = append(covers, entry)
			}
		}
	}
	draft.applySheets(sheets)
	slices.SortFunc(audio, func(a, b library.PackageEntry) int {
		if c := contenttype.CompareNames(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(sheets) == 0 {
		draft.applyFilenames(audio)
	}
	if sheetCount <= 1 && len(layouts) == 1 && (len(sheets) == 0 || len(sheets[0].sheet.Tracks) == strings.Count(layouts[0], ":")) {
		draft.DiscTOC = layouts[0]
	}
	slices.SortStableFunc(covers, compareCovers)
	var coverBytes int64
	for _, entry := range covers {
		coverBytes += entry.SizeBytes
		if coverBytes > 32<<20 {
			break
		}
		data, err := read(entry)
		if err != nil {
			return CDAlbumDraft{}, err
		}
		draft.CoverImage = cdCover(ctx, data)
		if draft.CoverImage != "" {
			break
		}
	}
	if draft.CoverImage == "" && len(audio) > 0 {
		first := audio[0]
		reader, closeFile, err := s.library.PackageSourceOpen(ctx, owner, input.ProviderID, input.RootID, first.SourcePath, first.Version)
		if err != nil {
			return CDAlbumDraft{}, err
		}
		defer closeFile()
		draft.CoverImage = cdCover(ctx, scraperlocal.EmbeddedArtwork(ctx, reader, first.SizeBytes))
		if err := reader.Validate(); err != nil {
			return CDAlbumDraft{}, err
		}
	}
	return draft, ctx.Err()
}
