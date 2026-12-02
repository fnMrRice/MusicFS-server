package pluginproto

import (
	"maps"
	"slices"
)

// IdentityOptions 由插件声明。宿主分别审核提供的服务、依赖的权限和配置字段。
type IdentityOptions struct {
	Permission    PermissionDeclaration `json:"permission"`
	Preference    []SettingDeclaration  `json:"preference,omitempty"`
	Configuration []SettingDeclaration  `json:"configuration,omitempty"`
}

func (o IdentityOptions) Validate() error {
	if err := o.Permission.Validate(); err != nil {
		return err
	}
	if len(o.Preference)+len(o.Configuration) > 128 {
		return Failure("PROTOCOL_MISMATCH", "Too many plugin settings")
	}
	seen := map[string]bool{}
	for _, fields := range [][]SettingDeclaration{o.Preference, o.Configuration} {
		for _, field := range fields {
			if seen[field.ID] || !field.valid() {
				return Failure("PROTOCOL_MISMATCH", "Invalid or duplicate plugin setting declaration")
			}
			seen[field.ID] = true
		}
	}
	return nil
}

func (o IdentityOptions) Clone() IdentityOptions {
	o.Permission.Provides = cloneNodes(o.Permission.Provides)
	o.Permission.Requires = slices.Clone(o.Permission.Requires)
	clone := func(fields []SettingDeclaration) []SettingDeclaration {
		result := slices.Clone(fields)
		for i, f := range result {
			f.Name, f.Description = maps.Clone(f.Name), maps.Clone(f.Description)
			result[i] = f.canonical()
		}
		return result
	}
	o.Preference, o.Configuration = clone(o.Preference), clone(o.Configuration)
	return o
}

// DefaultIdentityOptions 声明必需权限，其他权限由插件自行列出。
func DefaultIdentityOptions(required ...string) IdentityOptions {
	p := PermissionDeclaration{Provides: []PermissionNode{}, Requires: []PermissionRequirement{}}
	for _, name := range required {
		p.Requires = append(p.Requires, PermissionRequirement{Name: name, Required: true})
	}
	return IdentityOptions{Permission: p}
}

// DirectorySourceIdentityOptions 是目录来源实现扫描、读取和保存实例状态所需的权限。
func DirectorySourceIdentityOptions() IdentityOptions {
	return DefaultIdentityOptions("resource.directory.list", "resource.file.read", "database.write")
}
