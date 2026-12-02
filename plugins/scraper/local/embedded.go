package scraperlocal

import (
	"context"
	"fmt"
	"io"

	"github.com/fnMrRice/MusicFS-server/src/metadata/enrichment"
)

func (e *Engine) embedded(ctx context.Context, resource enrichment.Resource, reader io.ReaderAt) error {
	header, err := readBounded(ctx, reader, resource.SizeBytes, 0, min(10, resource.SizeBytes), 10)
	if err != nil {
		return err
	}
	if len(header) >= 10 && string(header[:3]) == "ID3" {
		return e.id3(ctx, resource, reader, header)
	}
	if len(header) >= 4 && string(header[:4]) == "fLaC" {
		return e.flac(ctx, resource, reader)
	}
	return fmt.Errorf("UNSUPPORTED: embedded metadata format unavailable")
}

// EmbeddedArtwork 复用本地刮削器的限量读取和图片校验，返回首份可用内嵌封面。
func EmbeddedArtwork(ctx context.Context, reader io.ReaderAt, size int64) []byte {
	e := Engine{request: enrichment.SearchRequest{Fields: []string{"artwork"}}, items: map[string]storedCandidate{}}
	var header [12]byte
	if _, err := reader.ReadAt(header[:], 0); err == nil {
		if string(header[4:8]) == "ftyp" {
			budget := 4096
			return mp4Cover(ctx, reader, 0, size, 0, &budget)
		}
		if offset, n := chunkID3(ctx, reader, size, header); n > 0 {
			reader = io.NewSectionReader(reader, offset, n)
			size = n
		}
	}
	_ = e.embedded(ctx, enrichment.Resource{SizeBytes: size}, reader)
	for _, item := range e.result.Candidates {
		if item.Status == "available" {
			return e.items[item.CandidateID].body
		}
	}
	return nil
}

func syncSafe(b []byte) (int, error) {
	if len(b) != 4 {
		return 0, fmt.Errorf("UNSUPPORTED: invalid syncsafe length")
	}
	value := 0
	for _, part := range b {
		if part&0x80 != 0 {
			return 0, fmt.Errorf("UNSUPPORTED: invalid syncsafe integer")
		}
		value = value<<7 | int(part)
	}
	return value, nil
}

func undoUnsynchronization(b []byte) []byte {
	output := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		output = append(output, b[i])
		if b[i] == 0xff && i+1 < len(b) && b[i+1] == 0 {
			i++
		}
	}
	return output
}
