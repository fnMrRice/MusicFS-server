package builtinplugins

import (
	"slices"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

// 管理目录与协议分派使用相同的插件声明。
func init() {
	for _, p := range resourceplugins.Builtins() {
		d := p.Descriptor()
		identity := &pluginproto.PluginIdentity{ID: d.ID, Name: d.Name, LocalizedNames: map[string]string{"zh-Hans": d.Name}, Features: []string{resource.Feature}}
		configured := func(c config.Config) bool {
			if c.ResourceLocations == nil && slices.Contains(d.Protocols, "file") {
				return true
			}
			if slices.ContainsFunc(c.ResourceLocations, func(loc resource.Location) bool {
				return slices.Contains(d.Protocols, loc.Protocol)
			}) {
				return true
			}
			return slices.Contains(d.Protocols, "https") && slices.ContainsFunc(c.Plugins, usesOnlineFiles)
		}
		err := plugincontrol.RegisterBuiltin(plugincontrol.BuiltinDeclaration{PluginID: d.ID, Identity: identity, Version: bundledplugin.Version(d.ID), Capabilities: d.Protocols, Configured: configured})
		if err != nil {
			panic(err)
		}
	}
}

// 在线音源通过平台 CDN 授权启用 HTTP 读取，无需额外声明固定文件位置。
func usesOnlineFiles(p config.Plugin) bool {
	platform := config.OnlinePlatform(p.PluginID)
	if platform == "" || !slices.ContainsFunc(p.Instances, p.CanStart) {
		return false
	}
	return slices.Contains(pluginproto.OnlineCapabilities(onlineplugins.Describe(platform)), "stream.resolve")
}
