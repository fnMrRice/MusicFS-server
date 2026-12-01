package options

import (
	"github.com/fnMrRice/MusicFS-server/plugins/database/declaration"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func Identity() *pluginproto.PluginIdentity {
	tls := declaration.Field("sslMode", "selection", "TLS mode", "TLS 模式",
		"How to encrypt and verify the database connection.", "选择数据库连接的加密和证书校验方式。", "verify-full")
	tls.Selections = []string{"disable", "require", "verify-ca", "verify-full"}
	return declaration.Native("postgres", "PostgreSQL",
		declaration.Field("host", "text", "Database host", "数据库地址", "Host name or IP address of the database server.", "数据库服务器的主机名或 IP 地址。", ""),
		declaration.Field("port", "number", "Port", "端口", "TCP port of the database server.", "数据库服务器的 TCP 端口。", 5432),
		declaration.Field("database", "text", "Database name", "数据库名", "Name of the MusicFS database.", "存储 MusicFS 数据的数据库名称。", ""),
		declaration.Field("user", "text", "User name", "用户名", "Database login role.", "连接数据库时使用的角色。", ""),
		tls,
		declaration.Field("sslRootCert", "text", "Root certificate file", "根证书文件", "Optional PEM certificate file. Relative paths use the plugin configuration directory.", "可选的 PEM 根证书文件。相对路径以插件配置目录为基准。", ""),
		declaration.Field("passwordFile", "text", "Password file", "密码文件", "File containing the password. Choose one password source. Relative paths use the plugin configuration directory.", "保存密码的文件。两种密码来源可任选其一。相对路径以插件配置目录为基准。", ""),
		declaration.Field("passwordEnv", "text", "Password environment variable", "密码环境变量", "Name of the environment variable containing the password.", "保存数据库密码的环境变量名称。", ""),
	)
}
