package backup

import (
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

// 只备份宿主确实审核的插件文件。目录中的临时文件、锁和任意其他文件都不进入备份。
func pluginOptionsPath(name string) bool {
	base, ok := strings.CutPrefix(name, "plugin-config/")
	if !ok || strings.ContainsAny(base, "/\\") {
		return false
	}
	id, ok := strings.CutSuffix(base, ".yaml")
	if !ok {
		return false
	}
	if bundledplugin.Version(id) != "" {
		return true
	}
	if _, ok := pluginconfig.Lookup(id); ok {
		return true
	}
	for _, builtin := range plugincontrol.BuiltinCatalog() {
		if builtin.PluginID == id {
			return true
		}
	}
	return false
}
