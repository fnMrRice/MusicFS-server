// Package netease declares the independently built NetEase Cloud Music plugin.
package netease

import (
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/source/online/internal/adapter"
	"github.com/fnMrRice/MusicFS-server/plugins/source/online/internal/policies"
	"github.com/fnMrRice/MusicFS-server/plugins/source/online/netease/driver"
	"github.com/fnMrRice/MusicFS-server/plugins/source/online/netease/quality"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginsettings"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
)

type Options = adapter.Options

func PlaybackQualityField() pluginsettings.Field { return quality.Field() }

func Plugin(options Options) provider.Plugin {
	descriptor := pluginproto.OnlinePolicy(online.Netease)
	field := PlaybackQualityField()
	descriptor.DownloadQualities = &pluginproto.QualityOptions{DefaultQuality: quality.Default, Options: field.Options}
	descriptor.Resources = policies.Resources(online.Netease)
	descriptor.Capabilities = policies.Capabilities(online.Netease)
	descriptor.Login = &online.LoginDescriptor{Method: "qr", Validation: "liveAccountPending"}
	descriptor.Plugin = &pluginproto.PluginIdentity{Execution: "native", Desc: "Search and stream music from NetEase Cloud Music.", Types: []string{"provider", "online-source"},
		ID: "musicfs.plugin.source.netease", Name: "NetEase Cloud Music",
		LocalizedNames: map[string]string{"zh": "网易云音乐", "zh-Hans": "网易云音乐", "zh-Hant": "網易雲音樂"},
		Features:       []string{"music-source"},
	}
	descriptor.Plugin.IdentityOptions = pluginproto.DefaultIdentityOptions(descriptor.Plugin.ID, descriptor.Plugin.Types)
	return provider.Plugin{
		Descriptor: descriptor, Version: bundledplugin.NetEaseVersion,
		PlaybackSettings: []pluginsettings.Field{field},
		NewClient: func(scope online.Scope, timeout time.Duration) (provider.Client, error) {
			opts := options
			opts.Timeout = timeout
			return New(scope, opts)
		},
	}
}

func New(scope online.Scope, options Options) (*adapter.Client, error) {
	return adapter.New(online.Netease, scope, options, driver.New)
}
