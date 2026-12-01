// Package resourceplugins 装配服务端内置的资源获取插件。
package resourceplugins

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/declaration"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/ftp"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/nas"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/webdav"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

// Builtin 同时绑定资源协议的实现和插件自身的静态声明。
type Builtin struct {
	resource.Plugin
	identity *pluginproto.PluginIdentity
}

func (b Builtin) Identity() *pluginproto.PluginIdentity { return b.identity.Clone() }

func reader(p resource.Plugin, englishName, englishDescription, chineseDescription string, access declaration.Access) Builtin {
	return Builtin{p, declaration.Native(p.Descriptor(), englishName, englishDescription, chineseDescription, access)}
}

var catalog = []Builtin{
	{local.Plugin{}, (local.Plugin{}).Identity()},
	reader(nas.Plugin{}, "NAS files", "Read and list files on approved SMB and NFS shares.", "读取并列举已授权 SMB 与 NFS 共享中的文件。", declaration.Access{ReadFiles: true, ListDirectories: true}),
	reader(httpfile.Plugin{}, "HTTP files", "Read an approved HTTP or HTTPS resource.", "读取已授权的 HTTP 或 HTTPS 资源。", declaration.Access{ReadFiles: true}),
	reader(ftp.Plugin{}, "FTP files", "Read and list files in approved FTP directories.", "读取并列举已授权 FTP 目录中的文件。", declaration.Access{ReadFiles: true, ListDirectories: true}),
	reader(webdav.Plugin{}, "WebDAV files", "Read and list files in approved WebDAV collections.", "读取并列举已授权 WebDAV 集合中的文件。", declaration.Access{ReadFiles: true, ListDirectories: true}),
}

func Builtins() []Builtin { return slices.Clone(catalog) }

func ForProtocol(protocol string) (resource.Plugin, bool) {
	for _, plugin := range catalog {
		if slices.Contains(plugin.Descriptor().Protocols, protocol) {
			return plugin.Plugin, true
		}
	}
	return nil, false
}
