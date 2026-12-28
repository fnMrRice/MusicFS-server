package plugins_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/commentavatars"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
)

func TestQQMusicCommentWorkerSearchReadAndReply(t *testing.T) {
	fixture := &qqCommentTransport{}
	cfg := onlineConfig(t, "", online.QQMusic)
	cfg.Transport = fixture
	w := onlineStart(t, cfg)
	host, err := onlinehost.New([]onlinehost.Runtime{{
		Owner: cfg.UserID, InstanceID: cfg.InstanceID, Platform: cfg.Platform,
		Provider: w, Enabled: true, ConfigRevision: "1",
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	loginOnlineFixture(t, w)
	instances, err := host.Instances(ctx, cfg.UserID)
	if err != nil || len(instances) != 1 || instances[0].Availability != "available" {
		t.Fatalf("Expected one active QQ Music account: %+v %v", instances, err)
	}
	capabilities := pluginproto.OnlineCapabilities(instances[0].OnlineDescriptor)
	for _, name := range []string{"search.tracks", "comments.list", "comments.post", "comments.reply"} {
		if !slices.Contains(capabilities, name) {
			t.Fatalf("QQ Music did not advertise %s", name)
		}
	}
	found, err := host.Search(ctx, cfg.UserID, cfg.InstanceID, online.SearchRequest{Query: "Synthetic", Limit: 20})
	if err != nil || len(found.Tracks) != 1 || found.Tracks[0].ExternalID != "Mid123" {
		t.Fatalf("QQ Music search did not return the song MID: %+v %v", found, err)
	}
	query := online.CommentQuery{ExternalID: found.Tracks[0].ExternalID, Sort: "hot", Limit: 20}
	page, err := host.TrackComments(ctx, cfg.UserID, cfg.InstanceID, query)
	if err != nil || len(page.Items) != 1 || page.Total != 1 || !page.CanPost || !page.CanReply ||
		page.Account == nil || page.Account.AccountID != "12345" || page.Account.DisplayName != "Listener" {
		t.Fatalf("Expected a writable QQ Music thread for the signed-in account: %+v %v", page, err)
	}
	item := page.Items[0]
	if item.Author.Name != "Writer" || item.Content != "Comment" || item.TimeMS != 1735000000000 ||
		item.LikeCount != 8 || !online.ValidExternalID(item.ID) {
		t.Fatalf("Unexpected QQ Music comment: %+v", item)
	}
	page.RegisterAvatars(commentavatars.New().Register)
	accountAvatar, authorAvatar := page.Account.AvatarURL, page.Items[0].Author.AvatarURL
	if accountAvatar == authorAvatar || !strings.HasPrefix(accountAvatar, "/api/v1/comment-avatars/") ||
		!strings.HasPrefix(authorAvatar, "/api/v1/comment-avatars/") {
		t.Fatal("Expected distinct cached avatar paths for the account and the comment author")
	}

	// 客户端只传评论页中的公开编号，由 QQ 插件还原带特殊字符的原编号。
	post := online.CommentPost{ExternalID: query.ExternalID, AccountID: page.Account.AccountID,
		AccountRevision: page.Account.Revision, Content: "Reply", ReplyTo: item.ID}
	receipt, err := host.PostTrackComment(ctx, cfg.UserID, cfg.InstanceID, post)
	if err != nil || !online.ValidExternalID(receipt.ID) || receipt.ID == item.ID || fixture.writes.Load() != 1 {
		t.Fatalf("Expected exactly one QQ Music reply: %+v %v", receipt, err)
	}
	if _, err := w.PlatformAccount(ctx, online.AccountRequest{Action: "logout"}); err != nil {
		t.Fatal(err)
	}
	_, err = host.PostTrackComment(ctx, cfg.UserID, cfg.InstanceID, post)
	onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
	if fixture.writes.Load() != 1 {
		t.Fatal("A signed-out reply reached QQ Music")
	}
}

// 仅替换上游传输，扫码、账号校验、搜索及评论均经过实际插件。
type qqCommentTransport struct{ writes atomic.Int32 }

func (f *qqCommentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}
	var body string
	switch r.URL.Host + r.URL.Path {
	case "ssl.ptlogin2.qq.com/ptqrshow":
		res.Header.Set("Set-Cookie", "qrsig=fixture-signature; Secure")
		body = "\x89PNG\r\n\x1a\nfixture"
	case "ssl.ptlogin2.qq.com/ptqrlogin":
		body = `ptuiCB('0','0','https://ssl.ptlogin2.graph.qq.com/check_sig?uin=12345&ptsigx=fixture-signature','0','OK','Test');`
	case "ssl.ptlogin2.graph.qq.com/check_sig":
		res.Header.Set("Set-Cookie", "p_skey=fixture-session; Secure")
	case "graph.qq.com/oauth2.0/authorize":
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		res.StatusCode = http.StatusFound
		res.Header.Set("Location", "https://y.qq.com/portal/wx_redirect.html?code=fixture-code&state="+url.QueryEscape(r.Form.Get("state")))
	case "u.y.qq.com/cgi-bin/musicu.fcg":
		data, err := f.rpc(r)
		if err != nil {
			return nil, err
		}
		body = `{"code":0,"req_0":{"code":0,"data":` + data + `}}`
	default:
		return nil, fmt.Errorf("unexpected QQ Music endpoint")
	}
	res.Body = io.NopCloser(strings.NewReader(body))
	return res, nil
}

func (f *qqCommentTransport) rpc(r *http.Request) (string, error) {
	var call struct {
		Comm    map[string]string
		Request struct {
			Module, Method string
			Param          map[string]any
		} `json:"req_0"`
	}
	if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
		return "", err
	}
	name := call.Request.Module + "/" + call.Request.Method
	if name == "QQConnectLogin.LoginServer/QQLogin" {
		return `{"musicid":12345,"musickey":"fixture-key","nick":"Listener"}`, nil
	}
	if call.Comm["authst"] != "fixture-key" || call.Comm["uin"] != "12345" {
		return "", fmt.Errorf("missing QQ Music account context")
	}
	param := call.Request.Param
	if strings.HasPrefix(name, "music.globalComment.") && (param["BizId"] != "123456" || param["BizType"] != float64(1)) {
		return "", fmt.Errorf("incorrect QQ Music song identifier or comment type")
	}
	switch name {
	case "music.UserInfo.userInfoServer/GetLoginUserInfo":
		return `{"info":{"logo":"https://pic6.y.qq.com/qqmusic/avatar/abc/140"}}`, nil
	case "music.search.SearchCgiService/DoSearchForQQMusicDesktop":
		return `{"code":0,"body":{"song":{"list":[{"mid":"Mid123","name":"Synthetic","singer":[{"name":"Artist"}],"interval":120}]}},"meta":{"curpage":1,"sum":1}}`, nil
	case "music.pf_song_detail_svr/get_song_detail_yqq":
		if param["song_mid"] != "Mid123" || param["song_id"] != float64(0) || param["song_type"] != float64(0) {
			return "", fmt.Errorf("invalid QQ Music song lookup")
		}
		return `{"track_info":{"mid":"Mid123","id":123456}}`, nil
	case "music.globalComment.CommentRead/GetHotCommentList":
		return `{"SubCode":0,"TotalCmNum":1,"AllowComment":1,"CommentList":{"Total":1,"HasMore":0,"Comments":[{
			"CmId":"1!Abc*","SongId":0,"Nick":"Writer","Avatar":"https://pic6.y.qq.com/qqmusic/avatar/def/140",
			"Content":"Comment","PubTime":1735000000,"PraiseNum":8,"SeqNo":"123"}]}}`, nil
	case "music.globalComment.CommentWriteServer/AddComment":
		f.writes.Add(1)
		if param["RepliedCmId"] != "1!Abc*" || param["Content"] != "Reply" {
			return "", fmt.Errorf("incorrect QQ Music reply target or content")
		}
		return `{"SubCode":0,"AddedCmId":"1!Xyz*"}`, nil
	default:
		return "", fmt.Errorf("unexpected QQ Music RPC %q", name)
	}
}
