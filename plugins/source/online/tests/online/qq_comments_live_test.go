package online_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	plugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

// 显式启用的公开响应检查。仅用测试账号走本地校验，向平台另建无账号、无 Cookie 的只读请求。
// 只报告数量，绝不打印或保存评论内容和用户资料。
func TestQQCommentPublicResponses(t *testing.T) {
	if os.Getenv("MUSICFS_QQ_COMMENT_PROBE") != "1" {
		t.Skip("Public QQ Music comment probe is disabled")
	}
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		var call qqCall
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Fatal(err)
		}
		switch call.Request.Module + "/" + call.Request.Method {
		case "music.pf_song_detail_svr/get_song_detail_yqq", "music.globalComment.CommentRead/GetHotCommentList",
			"music.globalComment.CommentRead/GetNewCommentList", "music.search.SearchCgiService/DoSearchForQQMusicDesktop":
		default:
			t.Fatal("Unexpected request in read-only probe")
		}
		comm := map[string]string{}
		for _, name := range []string{"ct", "cv", "platform", "format", "chid", "tmeLoginType"} {
			if value, ok := call.Comm[name]; ok {
				comm[name] = value
			}
		}
		data, err := json.Marshal(map[string]any{"comm": comm, "req_0": map[string]any{
			"module": call.Request.Module, "method": call.Request.Method, "param": call.Request.Param,
		}})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://u.y.qq.com/cgi-bin/musicu.fcg", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", r.UserAgent())
		req.Header.Set("Referer", "https://y.qq.com/")
		return http.DefaultTransport.RoundTrip(req)
	})
	c := scoped(t, online.QQMusic, transport)
	policy := plugins.Describe(online.QQMusic).Resources.BindPlatform(online.QQMusic)
	for _, sort := range []string{"hot", "latest"} {
		q := online.CommentQuery{ExternalID: "0039MnYb0qxYhV", Sort: sort, Limit: 20}
		seen := map[string]bool{}
		for i := 0; i < 3; i++ {
			result, err := c.TrackComments(t.Context(), q)
			if err != nil || len(result.Items) == 0 || result.NextCursor == "" || online.ValidateComments(policy, result, q) != nil {
				t.Fatalf("Invalid public %s comment page %d: %v", sort, i+1, err)
			}
			before := len(seen)
			for _, row := range result.Items {
				seen[row.ID] = true
			}
			if len(seen) == before {
				t.Fatalf("No new %s comments on page %d", sort, i+1)
			}
			q.Cursor = result.NextCursor
		}
		t.Logf("%s: %d distinct comments across three pages", sort, len(seen))
	}
	t.Run("search", func(t *testing.T) {
		search := scoped(t, online.QQMusic, transport)
		page, err := search.Search(t.Context(), online.SearchRequest{Query: "piano", Limit: 30})
		var failure *fault.Error
		if errors.As(err, &failure) && failure.Code == "RATE_LIMITED" {
			t.Skip("Anonymous search was rate limited by QQ Music")
		}
		if err != nil || len(page.Tracks) == 0 {
			t.Fatalf("No public QQ Music search results: %v", err)
		}
		if err := online.ValidateSearch(policy, page, 30); err != nil {
			t.Fatal(err)
		}
	})
}
