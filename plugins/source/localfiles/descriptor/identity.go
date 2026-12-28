// Package descriptor 供宿主装配和本地音乐 Worker 分别构造插件声明。
package descriptor

import "github.com/fnMrRice/MusicFS-server/sdk/pluginproto"

const PluginID = "musicfs.plugin.source.localfiles"

func Identity() *pluginproto.PluginIdentity {
	return &pluginproto.PluginIdentity{
		ID: PluginID, Name: "Local Music", Execution: "sandbox",
		Desc:            "Scan and read music files from authorized directories.",
		Types:           []string{pluginproto.TypeMusicSource},
		IdentityOptions: pluginproto.DirectorySourceIdentityOptions(),
		LocalizedNames:  map[string]string{"zh": "本地音乐", "zh-Hans": "本地音乐", "zh-Hant": "本機音樂", "ja": "ローカル音楽"},
		Features:        []string{"directory-source", "reader-directories"},
	}
}
