package online_test

import (
	"encoding/json"
	"strings"
	"testing"

	online "github.com/fnMrRice/MusicFS-server/plugins/source/online/internal/adapter"
)

func TestQQAccountRefreshesAvatarAfterRestore(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, raw, want string }{
		{"music", "https://pic6.y.qq.com/qqmusic/avatar/fixture/140", "https://pic6.y.qq.com/qqmusic/avatar/fixture/140"},
		{"music_cdn", "http://qpic.y.qq.com/account.png", "https://qpic.y.qq.com/account.png"},
		{"qq", "http://thirdqq.qlogo.cn/g/fixture/100", "https://thirdqq.qlogo.cn/g/fixture/100"},
		{"wechat", "//thirdwx.qlogo.cn/mmopen/fixture/96", "https://thirdwx.qlogo.cn/mmopen/fixture/96"},
		{"wechat_cdn", "http://wx.qlogo.cn/mmhead/fixture/96", "https://wx.qlogo.cn/mmhead/fixture/96"},
		{"music_default", "https://y.gtimg.cn/avatar.png", "https://y.gtimg.cn/avatar.png"},
		{"absent", "", ""},
		{"query", "https://thirdqq.qlogo.cn/avatar?token=private", ""},
		{"user", "https://user@pic6.y.qq.com/avatar", ""},
		{"port", "https://pic6.y.qq.com:443/avatar", ""},
		{"fragment", "https://pic6.y.qq.com/avatar#private", ""},
		{"api_host", "https://u.y.qq.com/cgi-bin/musicu.fcg", ""},
		{"suffix_attack", "https://thirdqq.qlogo.cn.example.org/avatar", ""},
		{"oversized", "https://pic6.y.qq.com/" + strings.Repeat("x", 2048), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"code":0,"req_0":{"code":0,"data":{"info":{"nickname":"Updated listener","logo":"` + tc.raw + `"}}}}`
			c := anonymousScoped(t, online.QQMusic, response(reply))
			secret, _ := json.Marshal(map[string]string{
				"platform": online.QQMusic, "userId": "user", "instanceId": "instance",
				"accountId": "12345", "name": "Saved listener", "musicKey": "fixture-key",
			})
			if _, err := c.Account(t.Context(), online.AccountRequest{Action: "restore", Secret: secret}); err != nil {
				t.Fatal(err)
			}
			checked, err := c.Account(t.Context(), online.AccountRequest{Action: "check"})
			if err != nil || checked.View.State != "signedIn" || checked.View.DisplayName != "Updated listener" || checked.View.AvatarURL != tc.want {
				t.Fatalf("Unexpected refreshed profile: %+v, %v", checked.View, err)
			}
			restored, err := c.Account(t.Context(), online.AccountRequest{Action: "restore", Secret: checked.Secret})
			if err != nil || restored.View.AvatarURL != tc.want || restored.View.State != "unverified" {
				t.Fatalf("Unexpected persisted profile: %+v, %v", restored.View, err)
			}
		})
	}
}

func TestQQInvalidTicketExpiresAccount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, body string }{
		{"gateway", `{"code":500026}`},
		{"request", `{"code":0,"req_0":{"code":500026}}`},
		{"login_required", `{"code":1000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := scoped(t, online.QQMusic, response(tc.body))
			_, err := c.Search(t.Context(), online.SearchRequest{Query: "fixture", Limit: 1})
			expectCode(t, err, "PLATFORM_AUTH_REQUIRED")
			view, err := c.PlatformSession(t.Context())
			if err != nil || view.State != "expired" || view.AccountID != "" || view.AvatarURL != "" {
				t.Fatalf("Invalid ticket retained account profile: %+v, %v", view, err)
			}
		})
	}
}
