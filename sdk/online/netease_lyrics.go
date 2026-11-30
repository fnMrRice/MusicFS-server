package online

import (
	"encoding/json"
	"regexp"
	"strings"
)

var neteaseLyricTimestamp = regexp.MustCompile(`^\[\d{1,3}:\d{2}(?:[.:]\d{1,3})?\]`)

// NeteaseLyricLine 读取普通 LRC 或网易云结构化署名行，保留无法识别的正文。
func NeteaseLyricLine(line string) string {
	line = strings.TrimSpace(line)
	for stamp := neteaseLyricTimestamp.FindString(line); stamp != ""; stamp = neteaseLyricTimestamp.FindString(line) {
		line = strings.TrimSpace(line[len(stamp):])
	}
	if !strings.HasPrefix(line, "{") {
		return line
	}
	var row struct {
		T *int64
		C []struct{ Tx *string }
	}
	if err := json.Unmarshal([]byte(line), &row); err != nil {
		input := strings.ReplaceAll(strings.TrimSuffix(line, `\`), `\:`, ":")
		if input == line || json.Unmarshal([]byte(input), &row) != nil {
			return line
		}
	}
	if row.T == nil || *row.T < 0 || len(row.C) == 0 {
		return line
	}
	var text strings.Builder
	for _, part := range row.C {
		if part.Tx == nil {
			return line
		}
		text.WriteString(*part.Tx)
	}
	return strings.TrimSpace(text.String())
}
