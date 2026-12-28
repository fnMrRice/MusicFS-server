package workpackages

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

var trackPrefix = regexp.MustCompile(`^([0-9]{1,3})[[:space:]]*[.．、_-][[:space:]]*(.+)$`)

func filenameTrack(name string) (number, composer, title string) {
	title = strings.TrimSuffix(path.Base(name), path.Ext(name))
	if parts := trackPrefix.FindStringSubmatch(title); parts != nil {
		number, title = parts[1], parts[2]
		before, after, ok := strings.Cut(title, " - ")
		if !ok {
			before, after, ok = strings.Cut(title, "-")
		}
		if ok && strings.TrimSpace(before) != "" && strings.TrimSpace(after) != "" {
			composer, title = draftLine(before), after
		}
	}
	return number, composer, draftLine(title)
}

func (draft *CDAlbumDraft) applyFilenames(audio []library.PackageEntry) {
	var tracks []string
	for i, file := range audio {
		number, composer, title := filenameTrack(file.Name)
		if title == "" {
			continue
		}
		if number == "" {
			number = fmt.Sprintf("%02d", i+1)
		}
		if composer != "" {
			credit := works.Credit{Role: "composer", Name: composer}
			if len(draft.Credits) < works.MaxCredits && !slices.Contains(draft.Credits, credit) {
				draft.Credits = append(draft.Credits, credit)
			}
			title = composer + " - " + title
		}
		tracks = append(tracks, number+". "+title)
	}
	text := []rune(strings.Join(tracks, "\n"))
	draft.Description = string(text[:min(len(text), works.MaxDescriptionLength)])
}
