package online_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

type qqCall struct {
	Comm    map[string]string
	Request struct {
		Module, Method string
		Param          map[string]any
	} `json:"req_0"`
}

func qqTransport(t *testing.T, handle func(qqCall) (string, error)) http.RoundTripper {
	t.Helper()
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		var call qqCall
		if r.Method != "POST" || r.URL.Host != "u.y.qq.com" || r.URL.Path != "/cgi-bin/musicu.fcg" ||
			json.NewDecoder(r.Body).Decode(&call) != nil || call.Comm["authst"] != "fixture-private-token" ||
			!strings.Contains(r.Header.Get("Cookie"), "qm_keyst=fixture-private-token") {
			t.Fatal("Missing authenticated QQ Music RPC")
		}
		data, err := handle(call)
		if err != nil {
			return nil, err
		}
		return response(`{"code":0,"req_0":{"code":0,"data":` + data + `}}`).RoundTrip(r)
	})
}

const qqDetail = `{"track_info":{"mid":"TestMid","id":12345}}`
const qqList = `{"SubCode":0,"TotalCmNum":58,"AllowComment":1,"CommentList":{"Total":50,"HasMore":1,"Comments":[
	{"CmId":"1!abc.XY-z*","Nick":" Alice ","Avatar":"http://thirdqq.qlogo.cn/g/fixture/100","Content":"Hello\r\nWorld","PubTime":1700000001,"PraiseNum":5,"SongId":0,
	"RepliedComments":[{"CmId":"1!parent*","Nick":"B","Content":"First"}]},
	{"CmId":"1!other","Nick":"C","Avatar":"https://invalid.example/avatar","Content":"Next","PubTime":1700000000,"SongId":12345,"SeqNo":"1704659643269172995"}
]}}`

func TestQQCommentPagesBindSongSortAndSequence(t *testing.T) {
	for _, sort := range []string{"hot", "latest"} {
		t.Run(sort, func(t *testing.T) {
			t.Parallel()
			lookups, pages := 0, 0
			c := scoped(t, online.QQMusic, qqTransport(t, func(call qqCall) (string, error) {
				if call.Request.Method == "get_song_detail_yqq" {
					lookups++
					return qqDetail, nil
				}
				param := call.Request.Param
				if call.Comm["ct"] != "24" || call.Comm["cv"] != "101010" || call.Comm["platform"] != "yqq.json" || call.Comm["format"] != "json" ||
					call.Request.Module != "music.globalComment.CommentRead" || param["BizId"] != "12345" || param["PageNum"] != float64(pages) {
					t.Fatal("Unexpected QQ Music comment request")
				}
				method, size, seq := "GetHotCommentList", 1, ""
				if sort == "latest" {
					method, size = "GetNewCommentList", 2
					if pages > 0 {
						seq = "1704659643269172995"
					}
				}
				if call.Request.Method != method || param["LastCommentSeqNo"] != seq || param["PageSize"] != float64(size) {
					t.Fatal("Invalid comment sequence or page size")
				}
				pages++
				if pages == 1 {
					return qqList, nil
				}
				return `{"SubCode":0,"CommentList":{"Total":50,"HasMore":0,"Comments":[]}}`, nil
			}))
			q := online.CommentQuery{ExternalID: "TestMid", Sort: sort, Limit: 2}
			page, err := c.TrackComments(t.Context(), q)
			if err != nil || page.Total != 58 || len(page.Items) != 2 || page.NextCursor == "" {
				t.Fatalf("Unexpected QQ Music comment page: %+v %v", page, err)
			}
			first := page.Items[0]
			if !online.ValidExternalID(first.ID) || first.Author.AvatarURL != "https://thirdqq.qlogo.cn/g/fixture/100" || first.Author.Name != "Alice" ||
				first.Content != "Hello\nWorld" || first.TimeMS != 1700000001000 || first.LikeCount != 5 || first.ReplyTo == nil || first.ReplyTo.Content != "First" || page.Items[1].Author.AvatarURL != "" {
				t.Fatalf("Invalid comment mapping: %+v", first)
			}
			q.Cursor = page.NextCursor
			for _, mutate := range []func(*online.CommentQuery){
				func(r *online.CommentQuery) { r.Limit++ },
				func(r *online.CommentQuery) { r.ExternalID = "other" },
				func(r *online.CommentQuery) { r.Sort = map[string]string{"hot": "latest", "latest": "hot"}[sort] },
			} {
				bad := q
				mutate(&bad)
				_, err = c.TrackComments(t.Context(), bad)
				expectCode(t, err, "INVALID_ARGUMENT")
			}
			last, err := c.TrackComments(t.Context(), q)
			if err != nil || last.NextCursor != "" || len(last.Items) != 0 || lookups != 1 || pages != 2 {
				t.Fatalf("Unexpected last page: %+v %v", last, err)
			}
		})
	}
}

func TestQQCommentWriteChecksReceiptAndNeverRetries(t *testing.T) {
	t.Parallel()
	const content = "蓝天 & 白云\n✨"
	var writes int
	c := scoped(t, online.QQMusic, qqTransport(t, func(call qqCall) (string, error) {
		if call.Request.Method == "get_song_detail_yqq" {
			return qqDetail, nil
		}
		req := call.Request
		if req.Module != "music.globalComment.CommentWriteServer" || req.Method != "AddComment" || req.Param["Content"] != content || req.Param["BizId"] != "12345" {
			t.Fatal("Unexpected QQ Music write payload")
		}
		writes++
		if writes == 1 {
			if _, exists := req.Param["RepliedCmId"]; exists {
				t.Fatal("New comment with a parent")
			}
			return `{"SubCode":0,"AddedCmId":"1!a.z-B*"}`, nil
		}
		if req.Param["RepliedCmId"] != "1!a.z-B*" {
			t.Fatal("Wrong reply target")
		}
		switch writes {
		case 2:
			return `{"SubCode":0,"AddedCmId":"1!second"}`, nil
		case 3:
			return `{"SubCode":0,"AddedCmId":""}`, nil
		case 4:
			return `{"SubCode":123,"VerifyUrl":"https://invalid.example/private"}`, nil
		case 5:
			return `{"SubCode":20015,"AddedCmId":"1!third"}`, nil
		default:
			return "", errors.New("response lost")
		}
	}))
	view, err := c.PlatformSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	post := online.CommentPost{ExternalID: "TestMid", Content: content, AccountID: view.AccountID, AccountRevision: "old"}
	_, err = c.PostTrackComment(t.Context(), post)
	expectCode(t, err, "RESOURCE_CHANGED")
	post.AccountRevision = view.Revision
	added, err := c.PostTrackComment(t.Context(), post)
	if err != nil || !online.ValidExternalID(added.ID) {
		t.Fatal(added, err)
	}
	for _, bad := range []string{"42", strings.Replace(added.ID, "12345", "54321", 1), added.ID + ":3"} {
		post.ReplyTo = bad
		_, err = c.PostTrackComment(t.Context(), post)
		expectCode(t, err, "INVALID_ARGUMENT")
	}
	post.ReplyTo = added.ID
	replied, err := c.PostTrackComment(t.Context(), post)
	if err != nil || replied.ID == added.ID || !online.ValidExternalID(replied.ID) {
		t.Fatal(replied, err)
	}
	for _, code := range []string{"TEMPORARY_FAILURE", "RISK_CONTROL", "ACCESS_DENIED", "TEMPORARY_FAILURE"} {
		_, err = c.PostTrackComment(t.Context(), post)
		expectCode(t, err, code)
	}
	if writes != 6 {
		t.Fatalf("Unexpected number of writes: %d", writes)
	}
}

func TestQQCommentBlankProfileAndMediaDoNotBreakPaging(t *testing.T) {
	t.Parallel()
	c := scoped(t, online.QQMusic, qqTransport(t, func(call qqCall) (string, error) {
		if call.Request.Method == "get_song_detail_yqq" {
			return qqDetail, nil
		}
		return `{"SubCode":0,"CommentList":{"Total":4,"HasMore":1,"Comments":[
			{"CmId":"1!first","Nick":"  ","Content":" ","PubTime":1700000001},
			{"CmId":"1!second","Nick":"C","Content":"","Pic":"image","PubTime":1700000000,"SeqNo":"123"}
		]}}`, nil
	}))
	page, err := c.TrackComments(t.Context(), online.CommentQuery{ExternalID: "TestMid", Sort: "latest", Limit: 2})
	if err != nil || len(page.Items) != 2 || page.NextCursor == "" || page.Items[0].Author.Name != "QQ 音乐用户" ||
		page.Items[0].Content != "[无文字内容]" || page.Items[1].Content != "[图片]" {
		t.Fatalf("Unexpected media placeholders: %+v %v", page, err)
	}
}

func TestQQCommentRateLimitKeepsLoginAndStopsRequests(t *testing.T) {
	t.Parallel()
	var calls int
	c := scoped(t, online.QQMusic, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return response(`{"code":0,"req_0":{"code":2001}}`).RoundTrip(r)
	}))
	_, err := c.Search(t.Context(), online.SearchRequest{Query: "Test", Limit: 20})
	expectCode(t, err, "RATE_LIMITED")
	_, err = c.TrackComments(t.Context(), online.CommentQuery{ExternalID: "TestMid", Sort: "hot", Limit: 20})
	expectCode(t, err, "RATE_LIMITED")
	view, err := c.PlatformSession(t.Context())
	if err != nil || view.State != "signedIn" || calls != 1 {
		t.Fatalf("Unexpected session or request count: %s %d %v", view.State, calls, err)
	}
}

func TestQQCommentValidation(t *testing.T) {
	for name, data := range map[string]string{
		"wrong MID":        `{"track_info":{"mid":"Other","id":12345}}`,
		"wrong song":       strings.Replace(qqList, `"SongId":0`, `"SongId":99`, 1),
		"missing sequence": strings.Replace(qqList, "1704659643269172995", "", 1),
		"duplicate":        strings.Replace(qqList, "1!other", "1!abc.XY-z*", 1),
		"missing status":   `{}`,
		"no progress":      `{"SubCode":0,"CommentList":{"Total":5,"HasMore":1,"Comments":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := scoped(t, online.QQMusic, qqTransport(t, func(call qqCall) (string, error) {
				if call.Request.Method == "get_song_detail_yqq" && name != "wrong MID" {
					return qqDetail, nil
				}
				if name != "wrong MID" && call.Request.Param["PageSize"] != float64(25) {
					t.Fatal("QQ page size exceeds upstream maximum")
				}
				return data, nil
			}))
			_, err := c.TrackComments(t.Context(), online.CommentQuery{ExternalID: "TestMid", Sort: "latest", Limit: 50})
			expectCode(t, err, "TEMPORARY_FAILURE")
		})
	}
}
