// Package declaration 构造数据库插件的原生执行声明和只读部署配置。
package declaration

import "github.com/fnMrRice/MusicFS-server/sdk/pluginproto"

func Native(backend, engine string, configuration ...pluginproto.SettingDeclaration) *pluginproto.PluginIdentity {
	id := "musicfs.plugin.storage." + backend
	types := []string{"database"}
	options := pluginproto.DefaultIdentityOptions(id, types)
	options.Configuration = configuration
	name := engine + " 数据库"
	return &pluginproto.PluginIdentity{
		ID: id, Name: engine + " Database", LocalizedNames: map[string]string{"zh": name, "zh_CN": name, "zh-Hans": name, "zh-Hant": engine + " 資料庫"},
		Desc:                  "Store the MusicFS library and plugin state in " + engine + ".",
		LocalizedDescriptions: map[string]string{"zh_CN": "使用 " + engine + " 存储 MusicFS 音乐库和插件状态。"},
		Types:                 types, Features: []string{"database"}, Execution: "native", IdentityOptions: options,
	}
}

func Field(id, kind, name, localizedName, description, localizedDescription string, value any) pluginproto.SettingDeclaration {
	return pluginproto.SettingDeclaration{
		ID: id, Type: kind, Name: map[string]string{"common": name, "zh_CN": localizedName},
		Description: map[string]string{"common": description, "zh_CN": localizedDescription}, Default: value,
	}
}
