// Package fileprobe 为文件代理集成测试提供客体和宿主共享的已审核身份。
package fileprobe

import "github.com/fnMrRice/MusicFS-server/sdk/pluginproto"

const ID = "test.directory.file-probe"

func Identity() *pluginproto.PluginIdentity {
	return &pluginproto.PluginIdentity{ID: ID, Name: "File probe", LocalizedNames: map[string]string{}, Desc: "Exercise scoped file calls.", Execution: "sandbox", Types: []string{"provider", "directory-source"}, Features: []string{"music-source"},
		IdentityOptions: pluginproto.IdentityOptions{Permission: pluginproto.PermissionDeclaration{Requires: []pluginproto.PermissionRequirement{
			{Name: "resource.file.read", Required: true}, {Name: "resource.file.write"}, {Name: "resource.directory.list", Required: true},
		}}},
	}
}
