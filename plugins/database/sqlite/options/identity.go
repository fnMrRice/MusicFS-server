// Package options 描述 SQLite 插件的配置，供宿主在打开数据库前解析部署文件。
package options

import (
	"github.com/fnMrRice/MusicFS-server/plugins/database/declaration"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

const DefaultPath = "musicfs.sqlite"
const DefaultStatePath = "providers/plugin-config.sqlite"

func Identity() *pluginproto.PluginIdentity {
	return declaration.Native("sqlite", "SQLite",
		declaration.Field("path", "text", "Library database file", "音乐库数据库文件",
			"An absolute path or a path relative to the data directory.", "可填写绝对路径或相对数据目录的路径。", DefaultPath),
		declaration.Field("statePath", "text", "Plugin state database file", "插件状态数据库文件",
			"An absolute path or a path relative to the data directory. Each plugin has its own namespace.", "可填写绝对路径或相对数据目录的路径。各插件使用独立命名空间。", DefaultStatePath),
	)
}
