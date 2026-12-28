package commentavatars

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxInputBytes     = 3 << 20
	maxPixels         = 4 << 20
	maxThumbnailBytes = 48 << 10
)

func (c *Cache) download(ctx context.Context, raw string) ([]byte, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	reader := httpfile.Reader{
		Transport: c.transport,
		Accept:    "image/jpeg, image/png, image/webp, image/gif",
		Authorize: func(_ context.Context, destination string) (string, error) {
			// 仅允许本次登记的完整地址，重定向不能借用该授权。
			if destination != raw {
				return "", domain.Fail("ACCESS_DENIED", "Unregistered avatar destination")
			}
			return raw, nil
		},
	}
	resp, err := reader.Open(ctx, raw)
	if err != nil {
		return nil, domain.Fail("SOURCE_UNAVAILABLE", "Avatar request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, domain.Fail("SOURCE_UNAVAILABLE", "Avatar unavailable")
	}
	invalid := domain.Fail("UNSUPPORTED", "Invalid or oversized avatar")
	if resp.ContentLength > maxInputBytes {
		return nil, invalid
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInputBytes+1))
	if err != nil || len(body) > maxInputBytes {
		return nil, invalid
	}
	// 宿主还注册了其他解码器，只把允许格式的字节送入图片解析。
	switch http.DetectContentType(body) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return nil, invalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > maxPixels {
		return nil, invalid
	}
	source, decoded, err := image.Decode(bytes.NewReader(body))
	if err != nil || decoded != format {
		return nil, invalid
	}
	// 居中裁成正方形，仅交付首帧缩略图，原图的元数据和尾随内容不进入缓存。
	b := source.Bounds()
	side := min(b.Dx(), b.Dy())
	if side < 1 {
		return nil, invalid
	}
	offset := b.Min.Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	crop := image.Rect(0, 0, side, side).Add(offset)
	size := min(side, 96)
	thumb := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), source, crop, draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, thumb); err != nil || buf.Len() > maxThumbnailBytes {
		return nil, invalid
	}
	return bytes.Clone(buf.Bytes()), nil
}
