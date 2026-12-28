package driver

import "net/url"

// 账号和评论共用同一组头像主机。仅返回规范化的显示地址，缺图不影响登录或评论读取。
func (*Client) AvatarURL(raw string) string {
	if raw == "" || len(raw) > 2048 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(u.Path) < 2 {
		return ""
	}
	switch u.Host {
	case "p1.music.126.net", "p2.music.126.net", "p3.music.126.net", "p4.music.126.net":
		u.Scheme = "https"
		if normalized := u.String(); len(normalized) <= 2048 {
			return normalized
		}
		return ""
	default:
		return ""
	}
}
