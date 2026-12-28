package builtinplugins

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/content/asmr"
	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/content/radio"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

// ContentTypes 按作品库注册顺序返回本次构建装配的内容类型。
func ContentTypes() []contenttypes.Plugin {
	return []contenttypes.Plugin{
		{Descriptor: cdalbum.Descriptor(), History: cdalbum.History, Organizer: cdalbum.PackageOrganizer(), DedicatedSource: true},
		{Descriptor: asmr.Descriptor(), History: asmr.History, Organizer: asmr.PackageOrganizer()},
		{Descriptor: radio.Descriptor(), History: radio.History, Organizer: radio.PackageOrganizer()},
	}
}

func init() {
	for _, d := range ContentTypes() {
		if err := plugincontrol.RegisterBuiltin(plugincontrol.BuiltinDeclaration{
			PluginID: d.PluginID, Identity: contentIdentity(d), Version: d.PluginVersion,
			Capabilities: d.Views, Configured: func(config.Config) bool { return true },
		}); err != nil {
			panic(err)
		}
	}
}

func contentIdentity(d contenttypes.Plugin) *pluginproto.PluginIdentity {
	if d.DedicatedSource {
		identity := pluginconfig.Identity(d.PluginID)
		if !pluginconfig.SupportsDirectories(d.PluginID) || identity == nil ||
			!slices.Contains(identity.Types, pluginproto.TypeContent) || !slices.Contains(identity.Types, pluginproto.TypeMusicSource) {
			panic("missing dedicated directory source for content plugin " + d.PluginID)
		}
		return identity
	}
	return &pluginproto.PluginIdentity{
		ID: d.PluginID, Name: d.Name, Execution: "native", Desc: d.Description,
		Types: []string{pluginproto.TypeContent}, LocalizedNames: map[string]string{},
		IdentityOptions: pluginproto.DefaultIdentityOptions(),
	}
}
