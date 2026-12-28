package localfiles

import (
	"github.com/fnMrRice/MusicFS-server/plugins/source/localfiles/descriptor"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// Identity 返回本地音乐插件独立的身份声明。
func Identity() *pluginproto.PluginIdentity {
	return descriptor.Identity()
}
