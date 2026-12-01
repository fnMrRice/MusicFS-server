package settings

import (
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginsettings"
)

// Declaration 将已有业务插件的设置控件投影为插件自述，保留选项和默认值。
func Declaration(f pluginsettings.Field) pluginproto.SettingDeclaration {
	labels := func(common string, translations map[string]string) map[string]string {
		values := map[string]string{"common": common}
		for k, v := range translations {
			values[strings.ReplaceAll(k, "-", "_")] = v
		}
		return values
	}
	description := f.Description
	if description == "" {
		description = f.Label
	}
	d := pluginproto.SettingDeclaration{ID: f.Key, Name: labels(f.Label, f.LocalizedLabels), Description: labels(description, f.LocalizedDescriptions), Type: f.Type, Default: f.DefaultValue}
	switch f.Type {
	case "checkbox":
		d.Type = "option"
	case "select":
		d.Type = "selection"
	case "multiselect":
		d.Type = "multiselection"
	case "number":
		if f.Decimal {
			d.Type = "decimal"
		}
	}
	for _, o := range f.Options {
		d.Selections = append(d.Selections, o.Value)
	}
	return d
}

func field(d pluginproto.SettingDeclaration, readonly bool) pluginsettings.Field {
	translated := func(values map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range values {
			if k != "common" {
				out[strings.ReplaceAll(k, "_", "-")] = v
			}
		}
		return out
	}
	f := pluginsettings.Field{Key: d.ID, Label: d.Name["common"], LocalizedLabels: translated(d.Name), Description: d.Description["common"], LocalizedDescriptions: translated(d.Description), DefaultValue: d.Default, ReadOnly: readonly, Type: d.Type}
	switch d.Type {
	case "option":
		f.Type = "checkbox"
	case "selection":
		f.Type = "select"
	case "multiselection":
		f.Type = "multiselect"
	case "number":
		step := 1.0
		f.Step = &step
	case "decimal":
		f.Type = "number"
		f.Decimal = true
	}
	for _, v := range d.Selections {
		f.Options = append(f.Options, pluginsettings.Option{Value: v, Label: v})
	}
	return f
}

// BindDeclaration 让管理 API、业务读取和插件自述使用相同的可写和只读字段。
func BindDeclaration(p Provider, identity *pluginproto.PluginIdentity) Provider {
	p.Schema.Fields = slices.Clone(p.Schema.Fields)
	existing := make(map[string]int, len(p.Schema.Fields))
	for i, f := range p.Schema.Fields {
		existing[f.Key] = i
	}
	declared := map[string]bool{}
	for _, group := range []struct {
		fields   []pluginproto.SettingDeclaration
		readonly bool
	}{{identity.Preference, false}, {identity.Configuration, true}} {
		for _, d := range group.fields {
			declared[d.ID] = true
			rendered := field(d, group.readonly)
			if i, ok := existing[d.ID]; ok {
				previous := p.Schema.Fields[i]
				rendered.Min, rendered.Max = previous.Min, previous.Max
				if len(previous.Options) != 0 {
					rendered.Options = previous.Options
				}
				p.Schema.Fields[i] = rendered
			} else {
				p.Schema.Fields = append(p.Schema.Fields, rendered)
			}
		}
	}
	for i := range p.Schema.Fields {
		f := &p.Schema.Fields[i]
		if !declared[f.Key] {
			d := Declaration(*f)
			identity.Preference = append(identity.Preference, d)
			f.Step = field(d, false).Step
		}
	}
	return p
}
