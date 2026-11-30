package workpackages

import (
	"context"
	"io"
	"path"
	"slices"
	"strings"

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
	snapshot, err := s.library.PackageSourceSnapshot(ctx, owner, input.ProviderID, input.RootID, input.Path)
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
	var covers []library.PackageEntry
	var textBytes int64
	sheetCount := 0
	draft.Credits = []works.Credit{}
	for _, entry := range snapshot.Entries {
		if entry.Path == "." {
			draft.Title = draftLine(entry.Name)
		}
		if entry.Kind == "directory" {
			continue
		}
		ext := strings.ToLower(path.Ext(entry.Name))
		switch ext {
		case ".cue", ".log":
			if ext == ".cue" {
				sheetCount++
			}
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
	return draft, ctx.Err()
}
