// Package resource 定义宿主与只读资源获取插件之间的接口。
package resource

import (
	"context"
	"io"
	"io/fs"
	"strings"
	"unicode"
)

const Feature = "resource-acquisition"

type Descriptor struct {
	ID        string
	Name      string
	Protocols []string
}

// Location 仅由宿主从部署配置创建。密码从指定环境变量读取。
type Location struct {
	ID          string `yaml:"id" json:"id"`
	Protocol    string `yaml:"protocol" json:"protocol"`
	Root        string `yaml:"root" json:"root"`
	Host        string `yaml:"host,omitempty" json:"host,omitempty"`
	Port        int    `yaml:"port,omitempty" json:"port,omitempty"`
	Username    string `yaml:"username,omitempty" json:"username,omitempty"`
	PasswordEnv string `yaml:"passwordEnv,omitempty" json:"passwordEnv,omitempty"`
	Domain      string `yaml:"domain,omitempty" json:"domain,omitempty"`
	UID         uint32 `yaml:"uid,omitempty" json:"uid,omitempty"`
	GID         uint32 `yaml:"gid,omitempty" json:"gid,omitempty"`
}

// Root 的目录句柄支持 fs.ReadDirFile。关闭根会同时回收协议连接。
type Root interface {
	fs.FS
	io.Closer
}

// IdentifiedRoot 提供远端文件系统及目录的身份，来源可据此检测共享被替换。
type IdentifiedRoot interface {
	Root
	Identity() string
}

type Plugin interface {
	Descriptor() Descriptor
	// ValidateLocation 校验协议字段和凭据引用，加载配置时无需连接远端。
	ValidateLocation(Location) error
	OpenRoot(context.Context, Location, string) (Root, error)
}

// ValidPath 在所有平台使用斜杠分隔的相对路径，单独的点表示根。
func ValidPath(name string) bool {
	return fs.ValidPath(name) && !strings.ContainsAny(name, `\:`) && strings.IndexFunc(name, unicode.IsControl) < 0
}
