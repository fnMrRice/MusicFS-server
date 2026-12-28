package provideronline_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

const commentFixture = `{"code":200,"data":{"comments":[
	{"commentId":9007199254740993,"threadId":"R_SO_4_42","time":1711111111111,"likedCount":23,"content":"A\r\nB",
	 "user":{"avatarUrl":"http://p1.music.126.net/avatar.jpg","nickname":"Summer","secret":"private"},
	 "beReplied":[{"beRepliedCommentId":9007199254740992,"content":"Earlier","user":{"nickname":"Winter"}}]},
	{"commentId":"95","time":1700000000000,"content":"Second",
	 "user":{"avatarUrl":"https://private.invalid/token=private","nickname":"Autumn"},
	 "beReplied":[{"beRepliedCommentId":13,"content":null}]}],
	"totalCount":101,"hasMore":true}}`

func commentResponse(body string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestWorkerTrackCommentPages(t *testing.T) {
	for _, sort := range []string{"hot", "latest"} {
		t.Run(sort, func(t *testing.T) {
			t.Parallel()
			var reads atomic.Int32
			peer := worker(t, transport(func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				page := reads.Add(1)
				if r.Method != "POST" || r.URL.Path != "/api/v2/resource/comments" || q.Get("threadId") != "R_SO_4_42" ||
					q.Get("pageSize") != "2" || q.Get("pageNo") != fmt.Sprint(page) {
					t.Errorf("unexpected comment page request: %v", r.URL)
				}
				sortCode, first, next := "2", "normalHot#0", "normalHot#2"
				if sort == "latest" {
					sortCode, first, next = "3", "0", "1700000000000"
				}
				if q.Get("sortType") != sortCode || page == 1 && q.Get("cursor") != first || page == 2 && q.Get("cursor") != next {
					t.Errorf("unexpected comment sort or cursor: %v", q)
				}
				if page == 1 {
					return commentResponse(commentFixture)
				}
				return commentResponse(`{"code":200,"data":{"comments":[],"totalCount":101,"hasMore":false}}`)
			}))
			hello(t, peer)
			ctx := context.Background()
			req := pluginproto.OnlineCommentQuery{Context: scope(), CommentQuery: online.CommentQuery{ExternalID: "42", Limit: 2, Sort: sort}}
			const method = "provider.online.trackComments"
			assertCode(t, peer.Call(ctx, method, req, nil), "PLATFORM_AUTH_REQUIRED")
			authenticate(t, peer)
			var first pluginproto.OnlineResult[online.CommentPage]
			if err := peer.Call(ctx, method, req, &first); err != nil || first.Context != req.Context {
				t.Fatalf("first page failed: %+v, %v", first, err)
			}
			page := first.Value
			if page.Total != 101 || len(page.Items) != 2 || page.NextCursor == "" {
				t.Fatalf("unexpected page: %+v", page)
			}
			item, other := page.Items[0], page.Items[1]
			if item.ID != "9007199254740993" || item.Author.Name != "Summer" || item.Author.AvatarURL != "https://p1.music.126.net/avatar.jpg" ||
				item.Content != "A\nB" || item.TimeMS != 1711111111111 || item.LikeCount != 23 || item.ReplyTo == nil ||
				*item.ReplyTo != (online.CommentQuote{ID: "9007199254740992", Name: "Winter", Content: "Earlier"}) ||
				other.Author.AvatarURL != "" || other.ReplyTo != nil {
				t.Fatalf("unexpected comment mapping: %+v %+v", item, other)
			}
			req.Cursor = page.NextCursor
			for _, mutate := range []func(*pluginproto.OnlineCommentQuery){
				func(r *pluginproto.OnlineCommentQuery) { r.ExternalID = "43" },
				func(r *pluginproto.OnlineCommentQuery) { r.Limit = 4 },
				func(r *pluginproto.OnlineCommentQuery) {
					r.Sort = map[string]string{"hot": "latest", "latest": "hot"}[sort]
				},
				func(r *pluginproto.OnlineCommentQuery) { r.Cursor += "x" },
			} {
				invalid := req
				mutate(&invalid)
				assertCode(t, peer.Call(ctx, method, invalid, nil), "INVALID_ARGUMENT")
			}
			var last pluginproto.OnlineResult[online.CommentPage]
			if err := peer.Call(ctx, method, req, &last); err != nil || last.Value.NextCursor != "" ||
				last.Value.Items == nil || len(last.Value.Items) != 0 || reads.Load() != 2 {
				t.Fatalf("last page failed: %+v, %v", last, err)
			}
		})
	}
}

func TestWorkerCommentPostsRequireSameLoginAndNeverRetry(t *testing.T) {
	t.Parallel()
	var writes atomic.Int32
	const content = "你好\nA&B + 🐱"
	peer := worker(t, transport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.Method != "POST" || q.Get("threadId") != "R_SO_4_42" || q.Get("content") != content ||
			!strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=fixture-private-token") {
			t.Error("missing comment payload or account")
		}
		switch writes.Add(1) {
		case 1:
			if r.URL.Path != "/api/resource/comments/add" || q.Has("commentId") {
				t.Error("unexpected add request")
			}
			return commentResponse(`{"code":200,"comment":{"commentId":9007199254740993,"threadId":"R_SO_4_42"}}`)
		case 2:
			if r.URL.Path != "/api/resource/comments/reply" || q.Get("commentId") != "9007199254740993" {
				t.Error("unexpected reply request")
			}
			return commentResponse(`{"code":200}`)
		case 3:
			return commentResponse(`{"code":403}`)
		default:
			return nil, errors.New("lost upstream response")
		}
	}))
	hello(t, peer)
	ctx := context.Background()
	req := pluginproto.OnlineCommentPost{Context: scope(), CommentPost: online.CommentPost{
		ExternalID: "42", AccountID: "12345", AccountRevision: "previous", Content: content,
	}}
	const method = "provider.online.postTrackComment"
	assertCode(t, peer.Call(ctx, method, req, nil), "PLATFORM_AUTH_REQUIRED")
	authenticate(t, peer)
	assertCode(t, peer.Call(ctx, method, req, nil), "RESOURCE_CHANGED")
	var account pluginproto.OnlineResult[online.AccountResult]
	query := pluginproto.OnlineAccount{Context: scope(), Request: online.AccountRequest{Action: "state"}}
	if err := peer.Call(ctx, "provider.online.account", query, &account); err != nil {
		t.Fatal(err)
	}
	req.AccountRevision = account.Value.View.Revision
	req.AccountID = "456"
	assertCode(t, peer.Call(ctx, method, req, nil), "RESOURCE_CHANGED")
	req.AccountID = "12345"
	req.ReplyTo = "other"
	assertCode(t, peer.Call(ctx, method, req, nil), "INVALID_ARGUMENT")
	req.ReplyTo = ""
	var added, replied pluginproto.OnlineResult[online.CommentReceipt]
	if err := peer.Call(ctx, method, req, &added); err != nil || added.Context != req.Context || added.Value.ID != "9007199254740993" {
		t.Fatalf("unexpected receipt: %+v, %v", added, err)
	}
	req.ReplyTo = added.Value.ID
	if err := peer.Call(ctx, method, req, &replied); err != nil || replied.Context != req.Context || replied.Value.ID != "" {
		t.Fatalf("unexpected reply receipt: %+v, %v", replied, err)
	}
	assertCode(t, peer.Call(ctx, method, req, nil), "ACCESS_DENIED")
	assertCode(t, peer.Call(ctx, method, req, nil), "TEMPORARY_FAILURE")
	if writes.Load() != 4 {
		t.Fatalf("unexpected number of upstream writes: %d", writes.Load())
	}
}
