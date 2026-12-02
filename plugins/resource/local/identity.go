package local

import (
	"github.com/fnMrRice/MusicFS-server/plugins/resource/declaration"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// Identity 将原生文件服务的实际操作与受管目录配置一起声明。
func (p Plugin) Identity() *pluginproto.PluginIdentity {
	identity := declaration.Native(p.Descriptor(), "Local files", "Read, write and list files in approved local directories.", "读取、写入及列举已授权本地目录中的文件。", declaration.Access{ReadFiles: true, WriteFiles: true, ListDirectories: true})
	identity.Preference = []pluginproto.SettingDeclaration{
		rootField("readRoots", "Additional readable directories", "额外可读目录"),
		rootField("writeRoots", "Additional writable directories", "额外可写目录"),
	}
	return identity
}

func rootField(id, english, chinese string) pluginproto.SettingDeclaration {
	return pluginproto.SettingDeclaration{
		ID: id, Type: "directoryList", Default: []pluginproto.DirectoryRoot{},
		Name:        map[string]string{"common": english, "zh_CN": chinese},
		Description: map[string]string{"common": "Each logical root ID identifies an absolute directory on the server.", "zh_CN": "每个目录标识对应服务器上的一个绝对目录。"},
	}
}
