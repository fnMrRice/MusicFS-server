// Package declaration 为原生资源插件提供带说明的权限节点和身份构造函数。
package declaration

import (
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

// Access 由具体读取器或其装配显式填写。列举、读取和写入可分别声明。
type Access struct{ ReadFiles, WriteFiles, ListDirectories bool }

func text(english, chinese string) map[string]string {
	return map[string]string{"common": english, "zh_CN": chinese}
}

func Native(d resource.Descriptor, englishName, englishDescription, chineseDescription string, access Access) *pluginproto.PluginIdentity {
	var children []pluginproto.PermissionNode
	var files []pluginproto.PermissionNode
	if access.ReadFiles {
		files = append(files, pluginproto.PermissionNode{Name: "read", Description: text("Read file contents within approved resources.", "读取已授权资源范围内的文件内容。")})
	}
	if access.WriteFiles {
		files = append(files, pluginproto.PermissionNode{Name: "write", Description: text("Write files within approved writable directories.", "写入已授权可写目录中的文件。")})
	}
	if len(files) > 0 {
		children = append(children, pluginproto.PermissionNode{Name: "file", Description: text("File operations.", "文件操作。"), Children: files})
	}
	if access.ListDirectories {
		children = append(children, pluginproto.PermissionNode{Name: "directory", Description: text("Directory operations.", "目录操作。"), Children: []pluginproto.PermissionNode{
			{Name: "list", Description: text("List entries within approved directories.", "列出已授权目录中的条目。")},
		}})
	}
	permission := pluginproto.PermissionDeclaration{Provides: []pluginproto.PermissionNode{}, Requires: []pluginproto.PermissionRequirement{}}
	if len(children) > 0 {
		permission.Provides = append(permission.Provides, pluginproto.PermissionNode{Name: "resource", Description: text("Access approved resources.", "访问已授权资源。"), Children: children})
	}
	return &pluginproto.PluginIdentity{
		ID: d.ID, Name: d.Name, LocalizedNames: map[string]string{"en": englishName, "zh-Hans": d.Name, "zh_CN": d.Name},
		Desc: englishDescription, LocalizedDescriptions: map[string]string{"zh_CN": chineseDescription},
		Execution: "native", Types: []string{resource.Feature}, Features: []string{resource.Feature},
		IdentityOptions: pluginproto.IdentityOptions{Permission: permission},
	}
}
