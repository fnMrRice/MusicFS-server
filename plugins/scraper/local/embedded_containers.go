package scraperlocal

import (
	"context"
	"encoding/binary"
	"io"
)

// WAV 和 AIFF 允许把 ID3 放在音频数据之后，只读取块头并跳过音频载荷。
func chunkID3(ctx context.Context, r io.ReaderAt, size int64, header [12]byte) (int64, int64) {
	var order binary.ByteOrder
	switch {
	case string(header[:4]) == "RIFF" && string(header[8:]) == "WAVE":
		order = binary.LittleEndian
	case string(header[:4]) == "FORM" && (string(header[8:]) == "AIFF" || string(header[8:]) == "AIFC"):
		order = binary.BigEndian
	default:
		return 0, 0
	}
	end := min(size, int64(order.Uint32(header[4:8]))+8)
	var chunk [8]byte
	for pos, count := int64(12), 0; pos <= end-8 && count < 4096 && ctx.Err() == nil; count++ {
		if _, err := r.ReadAt(chunk[:], pos); err != nil {
			break
		}
		n := int64(order.Uint32(chunk[4:]))
		pos += 8
		if n > end-pos {
			break
		}
		if string(chunk[:4]) == "id3 " || string(chunk[:4]) == "ID3 " {
			return pos, n
		}
		pos += n + n%2
	}
	return 0, 0
}

// iTunes 封面存放在 moov/udta/meta/ilst/covr/data，未知和媒体数据块只跳过。
func mp4Cover(ctx context.Context, r io.ReaderAt, pos, end int64, depth int, budget *int) []byte {
	var header [8]byte
	for pos <= end-8 && *budget > 0 && ctx.Err() == nil {
		*budget--
		if _, err := r.ReadAt(header[:], pos); err != nil {
			break
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		start := pos + 8
		if n == 1 {
			if start > end-8 {
				break
			}
			if _, err := r.ReadAt(header[:], start); err != nil {
				break
			}
			n = int64(binary.BigEndian.Uint64(header[:]))
			start += 8
		} else if n == 0 {
			n = end - pos
		}
		if n < start-pos || n > end-pos {
			break
		}
		pos += n
		var child int
		switch {
		case depth == 0 && kind == "moov":
			child = 1
		case depth == 1 && kind == "udta":
			child = 2
		case (depth == 1 || depth == 2) && kind == "meta":
			if pos-start < 4 {
				continue
			}
			start += 4
			child = 3
		case depth == 3 && kind == "ilst":
			child = 4
		case depth == 4 && kind == "covr":
			child = 5
		case depth == 5 && kind == "data":
			if pos-start <= 8 {
				continue
			}
			body, err := readBounded(ctx, r, end, start+8, pos-start-8, maxMetadataBytes)
			if err == nil {
				return body
			}
			continue
		default:
			continue
		}
		if picture := mp4Cover(ctx, r, start, pos, child, budget); len(picture) > 0 {
			return picture
		}
	}
	return nil
}
