package pluginconfig

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/source/directoryconfig"
	localdescriptor "github.com/fnMrRice/MusicFS-server/plugins/source/localfiles/descriptor"
	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// LocalFiles 返回官方本地文件插件声明，主要供显式装配和契约夹具使用。
func LocalFiles() *pluginproto.Configuration { return directoryconfig.Configuration() }

// 官方声明集中在装配层；新增可信插件调用 Register，不修改业务分支。
func init() {
	declarations := []Declaration{
		{ID: localdescriptor.PluginID, Role: "provider", SourceType: pluginproto.SourceLocal, Execution: "sandbox",
			Directories: ReaderDirectories, Configuration: directoryconfig.Configuration, DefaultInstance: "local",
			BundledWasmSHA256: func() string { return bundledplugin.LocalFilesWasmSHA256 }},
		{ID: cdalbum.PluginID, Role: "provider", SourceType: pluginproto.SourceLocal, Execution: "native",
			Directories: ReadOnlyLocalDirectories, Configuration: cdalbum.Configuration, Identity: cdalbum.Identity(),
			DefaultInstance: "cdrip", EnsureInstance: true},
		{ID: "musicfs.plugin.decoder.ffmpeg", Role: "audio", AudioTools: true, Execution: "native", AudioProcessing: true, Settings: true, DefaultInstance: "audio-default"},
		{ID: "musicfs.plugin.decoder.ncm", Execution: "native", Role: "audio", Settings: true, DefaultInstance: "ncm-default"},
		{ID: "musicfs.scraper.local", Execution: "native", Role: "scraper", SupportsMultipleInstances: true, DefaultInstance: "scraper-local"},
	}
	for _, entry := range []struct{ platform, instance string }{
		{online.Netease, "netease-public"}, {online.QQMusic, "qq-public"},
		{online.AppleMusic, "apple-public"}, {online.Bilibili, "bilibili-public"},
	} {
		p := onlineplugins.Plugin(entry.platform, onlineplugins.Options{})
		description := p.Descriptor
		declarations = append(declarations, Declaration{ID: description.Plugin.ID, Execution: "native", Role: "provider", SourceType: description.SourceType, Platform: description.Platform, SupportsMultipleInstances: true, Identity: description.Plugin, Version: p.Version,
			DefaultInstance: entry.instance, Settings: slices.Contains(pluginproto.OnlineCapabilities(description), "stream.resolve")})
	}
	for _, d := range declarations {
		if d.Version == "" {
			d.Version = bundledplugin.Version(d.ID)
		}
		if d.Identity == nil {
			d.Identity = builtinIdentity(d.ID)
		}
		if err := Register(d); err != nil {
			panic(err)
		}
	}
}
