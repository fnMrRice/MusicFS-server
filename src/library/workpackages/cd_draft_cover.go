package workpackages

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"path"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/library"
)

func coverRank(name string) int {
	stem := strings.TrimSuffix(strings.ToLower(name), strings.ToLower(path.Ext(name)))
	return slices.Index([]string{"cover", "front", "folder", "封面", "ジャケット"}, stem)
}

func compareCovers(a, b library.PackageEntry) int {
	return cmp.Or(cmp.Compare(strings.Count(a.Path, "/"), strings.Count(b.Path, "/")), cmp.Compare(coverRank(a.Name), coverRank(b.Name)), strings.Compare(a.Path, b.Path))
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
