package policies

import (
	"context"
	"net/url"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
)

func BilibiliAudioHost(host string) bool {
	return strings.HasSuffix(host, ".bilivideo.com") || strings.HasSuffix(host, ".bilivideo.cn") || strings.HasSuffix(host, ".bilivideo.net") || host == "upos-hz-mirrorakam.akamaized.net"
}

func AudioURL(platform, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err == nil && len(raw) <= 8192 && u.User == nil && u.Host == u.Hostname() && u.Fragment == "" {
		host := strings.ToLower(u.Host)
		switch platform {
		case online.Netease:
			if (u.Scheme == "https" || u.Scheme == "http") && NeteaseAudioHost(host) {
				u.Scheme = "https"
				return u.String(), nil
			}
		case online.Bilibili:
			if u.Scheme == "https" && BilibiliAudioHost(host) {
				return u.String(), nil
			}
		}
	}
	return "", fault.Fail("ACCESS_DENIED", "Online audio destination is not allowed")
}

func MediaGrant(platform string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, raw string) (string, error) {
		target, err := AudioURL(platform, raw)
		if err != nil {
			return "", err
		}
		u, _ := url.Parse(target)
		return target, provider.AuthorizeMediaOrigin(ctx, "https://"+u.Host)
	}
}
