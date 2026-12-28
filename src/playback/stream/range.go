package stream

import (
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// ValidateRangeHeader 校验范围语法和数量，具体长度、可满足性与多段响应由标准库处理。
func ValidateRangeHeader(value string) error {
	if value == "" {
		return nil
	}
	invalid := func() error { return domain.Fail("INVALID_ARGUMENT", "Invalid or excessive byte ranges") }
	ranges, ok := strings.CutPrefix(value, "bytes=")
	if !ok {
		return invalid()
	}
	// 逐段处理，避免为超出上限的请求分配所有片段。
	count := 0
	for raw := range strings.SplitSeq(ranges, ",") {
		count++
		if count > 16 {
			return invalid()
		}
		start, end, ok := strings.Cut(strings.TrimSpace(raw), "-")
		if !ok || start == "" && end == "" {
			return invalid()
		}
		var first, last uint64
		for i, value := range []string{start, end} {
			if value == "" {
				continue
			}
			// 禁止正负号，且字节偏移量必须能用标准库的 int64 表示。
			n, err := strconv.ParseUint(value, 10, 63)
			if err != nil {
				return invalid()
			}
			if i == 0 {
				first = n
			} else {
				last = n
			}
		}
		if start != "" && end != "" && last < first {
			return invalid()
		}
	}
	return nil
}
