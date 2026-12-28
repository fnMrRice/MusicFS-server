package plugins_test

import (
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestOnlineCommentsWireContract(t *testing.T) {
	scope := pluginproto.Context{InstanceID: "1463118e-e2d1-564a-ab70-05a357c1b9bf", UserID: "owner", TaskID: strings.Repeat("a", 48), TimeoutMs: 10000}
	request := func(method string, params any) {
		onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-1", "method": method, "params": params})
	}
	result := func(value any) {
		onlineContract(t, "", map[string]any{"jsonrpc": "2.0", "id": "h-1", "result": pluginproto.OnlineResult[any]{Context: scope, Value: value}})
	}
	query := pluginproto.OnlineCommentQuery{Context: scope, CommentQuery: online.CommentQuery{ExternalID: "42", Sort: "hot", Limit: 2}}
	request("provider.online.trackComments", query)
	comment := online.Comment{
		ID: "99", Content: "First line\nSecond line", TimeMS: 1700000000000, LikeCount: 42,
		Author:  online.CommentAuthor{Name: "A", AvatarURL: "https://images.example.org/a.jpg"},
		ReplyTo: &online.CommentQuote{ID: "98", Name: "B", Content: "Hello"},
	}
	result(online.CommentPage{Items: []online.Comment{comment}, Total: 3, NextCursor: "next"})
	result(online.CommentPage{Items: []online.Comment{}})
	post := pluginproto.OnlineCommentPost{Context: scope, CommentPost: online.CommentPost{
		ExternalID: "42", AccountID: "user", AccountRevision: "revision", Content: "好",
	}}
	request("provider.online.postTrackComment", post)
	result(online.CommentReceipt{})
	post.ReplyTo = "99"
	request("provider.online.postTrackComment", post)
	result(online.CommentReceipt{ID: "100"})
}
