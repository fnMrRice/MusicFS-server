// CD 专辑插件同时声明作品类型和抓轨目录来源。
package cdalbum

import (
	"github.com/fnMrRice/MusicFS-server/plugins/source/directoryconfig"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func Identity() *pluginproto.PluginIdentity {
	p := &pluginproto.PluginIdentity{ID: PluginID, Name: "CD Rips", Execution: "native",
		Desc:           "Import CD albums and tracks from authorized disc rip directories.",
		Types:          []string{pluginproto.TypeMusicSource, pluginproto.TypeContent},
		LocalizedNames: map[string]string{"zh": "CD 抓轨", "zh-Hans": "CD 抓轨", "zh-Hant": "CD 擷取", "ja": "CD リッピング"},
		Features:       []string{"directory-source"},
	}
	p.IdentityOptions = pluginproto.DirectorySourceIdentityOptions()
	return p
}

func Configuration() *pluginproto.Configuration {
	config := directoryconfig.Configuration()
	config.SchemaRevision = "cdrip-import-v1"
	return config
}
