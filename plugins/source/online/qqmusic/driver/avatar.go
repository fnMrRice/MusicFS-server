package driver

import (
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

// 头像只用图片主机，避免把账号或评论中的链接指向同域的业务接口。
var avatarPolicy = online.ResourcePolicy{ImageHosts: []string{
	"pic6.y.qq.com", "qpic.y.qq.com", "y.gtimg.cn", "thirdqq.qlogo.cn", "thirdwx.qlogo.cn", "wx.qlogo.cn",
}}

// AvatarURL 统一登录者和评论者的头像地址，交给宿主按 HTTPS 地址缓存。
func (*Client) AvatarURL(raw string) string {
	if len(raw) > 2048 {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if value, err := avatarPolicy.ImageURL(raw); err == nil && value != nil {
		return *value
	}
	return ""
}
