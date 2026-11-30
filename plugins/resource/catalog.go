// Package resourceplugins 装配服务端内置的资源获取插件。
package resourceplugins

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/ftp"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/nas"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/webdav"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

func Builtins() []resource.Plugin {
	return []resource.Plugin{local.Plugin{}, nas.Plugin{}, httpfile.Plugin{}, ftp.Plugin{}, webdav.Plugin{}}
}

func ForProtocol(protocol string) (resource.Plugin, bool) {
	for _, plugin := range Builtins() {
		if slices.Contains(plugin.Descriptor().Protocols, protocol) {
			return plugin, true
		}
	}
	return nil, false
}
