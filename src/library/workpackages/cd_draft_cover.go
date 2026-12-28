package workpackages

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

func coverCandidate(name string, size int64) bool {
	if size > 16<<20 || coverRank(name) < 0 {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".jfif", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff":
		return true
	}
	return false
}

func coverRank(name string) int {
	stem := strings.TrimSuffix(strings.ToLower(name), strings.ToLower(path.Ext(name)))
	if strings.HasPrefix(stem, "disk") || strings.HasPrefix(stem, "disc") {
		return 2
	}
	return slices.Index([]string{"cover", "album", "disk", "front", "folder", "封面", "ジャケット"}, stem)
}

func compareCovers(a, b library.PackageEntry) int {
	return cmp.Or(cmp.Compare(coverRank(a.Name), coverRank(b.Name)), cmp.Compare(strings.Count(a.Path, "/"), strings.Count(b.Path, "/")), strings.Compare(a.Path, b.Path))
}

func cdCover(ctx context.Context, data []byte) string {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return ""
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	longest := max(768, cfg.Width, cfg.Height)
	w, h := max(1, cfg.Width*768/longest), max(1, cfg.Height*768/longest)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		if ctx.Err() != nil {
			return ""
		}
		for x := range w {
			out.Set(x, y, source.At(source.Bounds().Min.X+(2*x+1)*cfg.Width/(2*w), source.Bounds().Min.Y+(2*y+1)*cfg.Height/(2*h)))
		}
	}
	var encoded bytes.Buffer
	for _, quality := range []int{85, 65} {
		encoded.Reset()
		if jpeg.Encode(&encoded, out, &jpeg.Options{Quality: quality}) == nil && encoded.Len() <= 512<<10 {
			return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
		}
	}
	return ""
}

func findCover(ctx context.Context, files []library.PackageEntry, read func(library.PackageEntry) ([]byte, error)) (string, error) {
	var total int64
	for _, file := range files {
		if total+file.SizeBytes > 32<<20 {
			continue
		}
		total += file.SizeBytes
		data, err := read(file)
		if err != nil {
			return "", err
		}
		if cover := cdCover(ctx, data); cover != "" {
			return cover, nil
		}
	}
	return "", ctx.Err()
}

var coverNumber = regexp.MustCompile(`(?i)^(?:disk|disc)[ _.-]*([0-9]{1,3})(?:[^0-9].*)?$`)

func coverDisc(name string) int {
	stem := strings.TrimSuffix(name, path.Ext(name))
	if m := coverNumber.FindStringSubmatch(stem); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func coversForDisc(covers []library.PackageEntry, target int) []library.PackageEntry {
	var selected []library.PackageEntry
	for _, f := range covers {
		n := coverDisc(f.Name)
		if n == 0 {
			n = discNumber(f.Path)
		}
		if n == target {
			selected = append(selected, f)
		}
	}
	return selected
}

func (d *CDAlbumDraft) discCovers(ctx context.Context, covers, fallback, audio []library.PackageEntry, read func(library.PackageEntry) ([]byte, error), embedded func(library.PackageEntry) (string, error)) error {
	raw, err := json.Marshal(d.Discs)
	if err != nil || len(raw) > works.MaxDiscPayload {
		return domain.Fail("LIMIT_EXCEEDED", "CD disc metadata exceeds the album size limit")
	}
	room := works.MaxDiscPayload - len(raw)
	for i := range d.Discs {
		disc := &d.Discs[i]
		if disc.Number == 0 {
			continue
		}
		local := coversForDisc(covers, disc.Number)
		cover, err := findCover(ctx, local, read)
		if err != nil {
			return err
		}
		if cover == "" && len(d.Discs) > 1 {
			for _, f := range audio {
				if discNumber(f.Path) == disc.Number {
					cover, err = embedded(f)
					break
				}
			}
			if err != nil {
				return err
			}
		}
		if cover == "" {
			cover, err = findCover(ctx, coversForDisc(fallback, disc.Number), read)
			if err != nil {
				return err
			}
			if i == 0 && d.CoverImage == "" {
				d.CoverImage = cover
			}
		}
		if cover != "" && (cover != d.CoverImage || len(local) > 0) && len(cover)+32 <= room {
			disc.CoverImage = cover
			room -= len(cover) + 32
		}
	}
	return nil
}
