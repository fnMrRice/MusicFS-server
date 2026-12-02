package pluginproto

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// SettingDeclaration 用同一组类型描述网页偏好和只读配置。
type SettingDeclaration struct {
	ID          string            `json:"id"`
	Name        map[string]string `json:"name"`
	Description map[string]string `json:"description"`
	Type        string            `json:"type"`
	Selections  []string          `json:"selections,omitempty"`
	Default     any               `json:"default"`
}

func validSettingLabels(labels map[string]string) bool {
	if len(labels) > 64 || labels["common"] == "" {
		return false
	}
	seen := map[string]bool{}
	for key, text := range labels {
		if !utf8.ValidString(text) || len(text) > 4096 || strings.TrimSpace(text) == "" || strings.ContainsFunc(text, unicode.IsControl) {
			return false
		}
		if key == "common" {
			continue
		}
		tag, err := language.Parse(strings.ReplaceAll(key, "_", "-"))
		if err != nil || seen[tag.String()] {
			return false
		}
		seen[tag.String()] = true
	}
	return true
}

func (f SettingDeclaration) valid() bool {
	if !validSettingID(f.ID) || !validSettingLabels(f.Name) || !validSettingLabels(f.Description) {
		return false
	}
	choice := f.Type == "selection" || f.Type == "multiselection"
	if choice != (len(f.Selections) > 0) || len(f.Selections) > 256 {
		return false
	}
	for _, value := range f.Selections {
		if value == "" || len(value) > 512 || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return false
		}
	}
	return f.ValidValue(f.Default)
}

func (f SettingDeclaration) canonical() SettingDeclaration {
	options := make([]string, 0, len(f.Selections))
	for _, s := range f.Selections {
		if !slices.Contains(options, s) {
			options = append(options, s)
		}
	}
	f.Selections = options
	if value, ok := f.NormalizeValue(f.Default); ok {
		f.Default = value
	}
	return f
}

func (f SettingDeclaration) MarshalJSON() ([]byte, error) {
	type declaration SettingDeclaration
	return json.Marshal(declaration(f.canonical()))
}

func (f *SettingDeclaration) UnmarshalJSON(data []byte) error {
	type declaration SettingDeclaration
	var wire declaration
	if err := strictDeclarationJSON(data, &wire); err != nil {
		return err
	}
	*f = SettingDeclaration(wire).canonical()
	return nil
}

func validSettingID(id string) bool {
	if len(id) == 0 || len(id) > 160 {
		return false
	}
	for _, part := range strings.Split(id, ".") {
		if len(part) == 0 {
			return false
		}
		for _, r := range part {
			if (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}

func (f SettingDeclaration) ValidValue(value any) bool {
	_, ok := f.NormalizeValue(value)
	return ok
}

// NormalizeValue 对文件、默认值和接口使用相同校验。多选保留每项首次出现的顺序。
func (f SettingDeclaration) NormalizeValue(value any) (any, bool) {
	switch f.Type {
	case "directoryList":
		return normalizeDirectoryList(value)
	case "text":
		v, ok := value.(string)
		return v, ok && utf8.ValidString(v) && utf8.RuneCountInString(v) <= 4096
	case "option":
		v, ok := value.(bool)
		return v, ok
	case "selection":
		v, ok := value.(string)
		return v, ok && slices.Contains(f.Selections, v)
	case "number", "decimal":
		if value == nil {
			return nil, false
		}
		raw, err := json.Marshal(value)
		var n float64
		if err != nil || json.Unmarshal(raw, &n) != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, false
		}
		if f.Type == "number" && (math.Trunc(n) != n || math.Abs(n) > 9007199254740991) {
			return nil, false
		}
		return n, true
	case "multiselection":
		var values []string
		switch items := value.(type) {
		case []string:
			if items == nil {
				return nil, false
			}
			values = items
		case []any:
			if items == nil {
				return nil, false
			}
			for _, item := range items {
				s, ok := item.(string)
				if !ok {
					return nil, false
				}
				values = append(values, s)
			}
		default:
			return nil, false
		}
		unique := []string{}
		for _, s := range values {
			if !slices.Contains(f.Selections, s) {
				return nil, false
			}
			if !slices.Contains(unique, s) {
				unique = append(unique, s)
			}
		}
		return unique, true
	}
	return nil, false
}
