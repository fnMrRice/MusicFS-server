package pluginproto

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// PluginIdentity 由插件声明。协议读写统一采用语言映射，实例名和账号昵称独立保存。
type PluginIdentity struct {
	IdentityOptions
	ID                    string            `json:"id"`
	Name                  string            `json:"-"`
	Desc                  string            `json:"-"`
	Types                 []string          `json:"type"`
	Execution             string            `json:"execution"`
	LocalizedNames        map[string]string `json:"-"`
	LocalizedDescriptions map[string]string `json:"-"`
	Features              []string          `json:"features"`
}

type OnlinePlugin = PluginIdentity

// identityWire 是所有控制协议与 HTTP 管理接口共用的插件自述。
type identityWire struct {
	IdentityOptions
	ID          string            `json:"id"`
	Name        map[string]string `json:"name"`
	Description map[string]string `json:"description"`
	Types       []string          `json:"type"`
	Execution   string            `json:"execution"`
	Features    []string          `json:"features"`
}

func localizedText(common string, values map[string]string) map[string]string {
	out := map[string]string{"common": common}
	for key, value := range values {
		out[strings.ReplaceAll(key, "-", "_")] = value
	}
	return out
}

func splitLocalized(values map[string]string) (string, map[string]string, error) {
	common := values["common"]
	if common == "" {
		return "", nil, Failure("PROTOCOL_MISMATCH", "Localized plugin text requires common")
	}
	out := make(map[string]string, len(values)-1)
	for key, value := range values {
		if key == "common" {
			continue
		}
		key = strings.ReplaceAll(key, "_", "-")
		if _, duplicate := out[key]; duplicate {
			return "", nil, Failure("PROTOCOL_MISMATCH", "Duplicate plugin language tag")
		}
		out[key] = value
	}
	return common, out, nil
}

func (p PluginIdentity) MarshalJSON() ([]byte, error) {
	return json.Marshal(identityWire{IdentityOptions: p.IdentityOptions, ID: p.ID, Name: localizedText(p.Name, p.LocalizedNames), Description: localizedText(p.Desc, p.LocalizedDescriptions), Types: p.Types, Execution: p.Execution, Features: p.Features})
}

func (p *PluginIdentity) UnmarshalJSON(raw []byte) error {
	var wire identityWire
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&wire); err != nil {
		return err
	}
	if wire.Permission.Provides == nil || wire.Permission.Requires == nil {
		return Failure("PROTOCOL_MISMATCH", "Plugin permission must declare provides and requires arrays")
	}
	name, names, err := splitLocalized(wire.Name)
	if err != nil {
		return err
	}
	description, descriptions, err := splitLocalized(wire.Description)
	if err != nil {
		return err
	}
	value := PluginIdentity{IdentityOptions: wire.IdentityOptions, ID: wire.ID, Name: name, LocalizedNames: names, Desc: description, LocalizedDescriptions: descriptions, Types: wire.Types, Execution: wire.Execution, Features: wire.Features}
	if err := value.Validate(value.ID); err != nil {
		return err
	}
	*p = value
	return nil
}

func (p *PluginIdentity) Clone() *PluginIdentity {
	if p == nil {
		return nil
	}
	copy := *p
	copy.LocalizedNames = maps.Clone(p.LocalizedNames)
	copy.LocalizedDescriptions = maps.Clone(p.LocalizedDescriptions)
	copy.IdentityOptions = p.IdentityOptions.Clone()
	copy.Features = slices.Clone(p.Features)
	copy.Types = slices.Clone(p.Types)
	return &copy
}

var onlineLanguageTag = regexp.MustCompile(`^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$`)
var pluginFeature = regexp.MustCompile(`^[a-z][a-z0-9]*([.-][a-z0-9]+)*$`)

func (p *PluginIdentity) Validate(expectedID string) error {
	if p == nil || expectedID == "" || p.ID != expectedID || !onlineDisplayName(p.Name) || p.LocalizedNames == nil || len(p.LocalizedNames) > 64 || len(p.LocalizedDescriptions) > 64 || p.Features == nil || len(p.Features) > 32 {
		return Failure("PROTOCOL_MISMATCH", "Invalid plugin display identity")
	}
	if !utf8.ValidString(p.Desc) || strings.TrimSpace(p.Desc) != p.Desc || p.Desc == "" || utf8.RuneCountInString(p.Desc) > 1024 || strings.ContainsFunc(p.Desc, unicode.IsControl) || len(p.Types) == 0 || len(p.Types) > 32 {
		return Failure("PROTOCOL_MISMATCH", "Invalid plugin description or types")
	}
	types := make(map[string]bool, len(p.Types))
	for _, kind := range p.Types {
		if len(kind) > 64 || !pluginFeature.MatchString(kind) || types[kind] {
			return Failure("PROTOCOL_MISMATCH", "Invalid or duplicate plugin type")
		}
		types[kind] = true
	}
	if p.Execution != "sandbox" && p.Execution != "native" {
		return Failure("PROTOCOL_MISMATCH", "Invalid plugin execution declaration")
	}
	seen := map[string]bool{}
	for _, feature := range p.Features {
		if len(feature) > 64 || !pluginFeature.MatchString(feature) || seen[feature] {
			return Failure("PROTOCOL_MISMATCH", "Invalid plugin feature")
		}
		seen[feature] = true
	}
	if err := validateTranslations(p.LocalizedNames, 128); err != nil {
		return err
	}
	if err := validateTranslations(p.LocalizedDescriptions, 1024); err != nil {
		return err
	}
	return p.IdentityOptions.Validate()
}

func validateTranslations(values map[string]string, max int) error {
	seen := make(map[string]bool, len(values))
	for tag, value := range values {
		tag = strings.ReplaceAll(tag, "_", "-")
		key := strings.ToLower(tag)
		if key == "common" || len(tag) > 63 || !onlineLanguageTag.MatchString(tag) || seen[key] || value == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > max || strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
			return Failure("PROTOCOL_MISMATCH", "Invalid plugin translation")
		}
		if _, err := language.Parse(tag); err != nil {
			return Failure("PROTOCOL_MISMATCH", "Invalid plugin language tag")
		}
		seen[key] = true
	}
	return nil
}

func onlineDisplayName(value string) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) > 0 && utf8.RuneCountInString(value) <= 128 && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}

// Clone returns a detached copy of a validated, JSON-compatible descriptor.
func (d OnlineDescriptor) Clone() OnlineDescriptor {
	encoded, _ := json.Marshal(d)
	var copy OnlineDescriptor
	_ = json.Unmarshal(encoded, &copy)
	return copy
}
