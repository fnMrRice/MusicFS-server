package builtinplugins

import (
	"net/http"

	"github.com/fnMrRice/MusicFS-server/plugins/scraper/online"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func init() {
	for _, p := range online.Catalog(http.DefaultClient, online.EnvironmentCredentials()) {
		d := p.Descriptor()
		provider, configurable := p.(scraper.SettingsProvider)
		identity := &pluginproto.PluginIdentity{ID: d.PluginID, Name: d.Name, Execution: "native", Desc: "Retrieve metadata from " + d.Name + ".", Types: []string{"scraper"}, LocalizedNames: map[string]string{}, Features: []string{"metadata", d.Type}}
		identity.IdentityOptions = pluginproto.DefaultIdentityOptions(identity.ID, identity.Types)
		if configurable {
			for _, f := range provider.SettingsSchema().Fields {
				identity.Preference = append(identity.Preference, settings.Declaration(f))
			}
		}
		if err := plugincontrol.RegisterBuiltin(plugincontrol.BuiltinDeclaration{PluginID: d.PluginID, Identity: identity, Version: bundledplugin.Version(d.PluginID), Capabilities: d.Fields, SettingsAvailable: configurable, Configured: func(config.Config) bool { return d.Available }}); err != nil {
			panic(err)
		}
	}
}
