package works

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

const MaxCoverBytes = 512 << 10

// DecodeCoverData 读取受限的 JPEG/PNG data URL，返回原始图片和它声明的媒体类型。
func DecodeCoverData(value string) ([]byte, string, error) {
	head, encoded, ok := strings.Cut(value, ",")
	if !ok || (head != "data:image/jpeg;base64" && head != "data:image/png;base64") ||
		encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(MaxCoverBytes) {
		return nil, "", domain.Fail("INVALID_ARGUMENT", "Expected a JPEG or PNG cover up to 512 KiB")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) > MaxCoverBytes {
		return nil, "", domain.Fail("INVALID_ARGUMENT", "Invalid cover image data")
	}
	return data, strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64"), nil
}

func normalizeAlbumInput(request *CreateRequest) error {
	if request.CoverImage == "" && request.CoverURL == "" && request.DiscTOC == "" {
		return nil
	}
	if request.ContentType != "cd_album" || request.CoverImage != "" && request.CoverURL != "" {
		return domain.Fail("INVALID_ARGUMENT", "Expected CD album data with at most one cover")
	}
	if request.DiscTOC != "" {
		request.DiscTOC = strings.TrimSpace(request.DiscTOC)
		if _, err := scraper.ParseDiscTOC(request.DiscTOC); err != nil {
			return err
		}
	}
	if request.CoverURL != "" {
		u, err := url.Parse(request.CoverURL)
		if len(request.CoverURL) > 4096 || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Port() != "" {
			return domain.Fail("INVALID_ARGUMENT", "Invalid album cover URL")
		}
	}
	if request.CoverImage != "" {
		data, mime, err := DecodeCoverData(request.CoverImage)
		if err != nil {
			return err
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || mime != "image/"+format || config.Width < 1 || config.Height < 1 || config.Width > 2048 || config.Height > 2048 {
			return domain.Fail("INVALID_ARGUMENT", "Invalid cover image type or dimensions")
		}
		if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
			return domain.Fail("INVALID_ARGUMENT", "Invalid cover image content")
		}
	}
	return nil
}
