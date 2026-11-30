package builtinplugins

import (
	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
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
		err := plugincontrol.RegisterBuiltin(plugincontrol.BuiltinDeclaration{PluginID: d.ID, Identity: identity, Version: bundledplugin.Version(d.ID), Capabilities: d.Protocols, Configured: func(config.Config) bool { return true }})
		if err != nil {
			panic(err)
		}
	}
}
