package provider_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
)

type commentClient struct {
	testClient
	sent atomic.Int32
}

func (*commentClient) TrackComments(_ context.Context, q online.CommentQuery) (online.CommentPage, error) {
	comment := online.Comment{ID: "99", Author: online.CommentAuthor{Name: "A"}, TimeMS: 123, Content: q.Sort}
	if q.Cursor == "bad" {
		comment.Author.AvatarURL = "https://outside.example.org/avatar.jpg"
	}
	return online.CommentPage{Items: []online.Comment{comment}, Total: 1}, nil
}

func (c *commentClient) PostTrackComment(_ context.Context, _ online.CommentPost) (online.CommentReceipt, error) {
	c.sent.Add(1)
	return online.CommentReceipt{ID: "100"}, nil
}

func TestWorkerCommentScopesAndCapabilities(t *testing.T) {
	for _, write := range []string{"comments.post", "comments.reply"} {
		t.Run(write, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client := &commentClient{}
			client.accountView.Store(&online.AccountView{State: "signedIn", AccountID: "user", Revision: "revision"})
			plugin := fixturePlugin(client)
			plugin.Descriptor.Capabilities = online.DeclareCapabilities("comments.list", write)
			left, right := net.Pipe()
			done := make(chan error, 1)
			go func() { done <- provider.Run(ctx, plugin, right, right) }()
			host := pluginproto.NewPeer(ctx, left, left, "h-", nil)
			defer func() { host.Close(); <-done }()
			hello := pluginproto.OnlineHello{
				Hello: pluginproto.Hello{ProtocolVersion: pluginproto.ProtocolVersion, InstanceID: instanceid.Canonical("comments"),
					Nonce: fault.NewID(), ConfigRevision: pluginproto.OnlineRevision},
				UserID: "owner", TimeoutMs: 3000,
			}
			if err := host.Call(ctx, "host.hello", hello, nil); err != nil {
				t.Fatal(err)
			}
			scope := pluginproto.Context{InstanceID: hello.InstanceID, UserID: hello.UserID, TaskID: fault.NewID(), TimeoutMs: 1000}
			query := pluginproto.OnlineCommentQuery{Context: scope, CommentQuery: online.CommentQuery{ExternalID: "42", Sort: "latest", Limit: 1}}
			var page pluginproto.OnlineResult[online.CommentPage]
			if err := host.Call(ctx, "provider.online.trackComments", query, &page); err != nil || page.Context != scope || page.Value.Items[0].Content != "latest" {
				t.Fatal(page, err)
			}
			query.Cursor = "bad"
			if err := host.Call(ctx, "provider.online.trackComments", query, nil); pluginproto.ErrorCode(err) != "PROTOCOL_MISMATCH" {
				t.Fatal("accepted an undeclared avatar host", err)
			}
			post := pluginproto.OnlineCommentPost{Context: scope, CommentPost: online.CommentPost{ExternalID: "42", AccountID: "user", AccountRevision: "revision", Content: "Hello"}}
			if write == "comments.reply" {
				post.ReplyTo = "99"
			}
			wrong := post
			wrong.Context.UserID = "different-user"
			if err := host.Call(ctx, "provider.online.postTrackComment", wrong, nil); pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
				t.Fatal("accepted a different user", err)
			}
			wrong = post
			wrong.ExternalID = "not-a-song"
			if err := host.Call(ctx, "provider.online.postTrackComment", wrong, nil); pluginproto.ErrorCode(err) != "INVALID_ARGUMENT" {
				t.Fatal("accepted an invalid track", err)
			}
			wrong = post
			if write == "comments.post" {
				wrong.ReplyTo = "99"
			} else {
				wrong.ReplyTo = ""
			}
			if err := host.Call(ctx, "provider.online.postTrackComment", wrong, nil); pluginproto.ErrorCode(err) != "UNSUPPORTED" {
				t.Fatal("accepted a disabled capability", err)
			}
			var receipt pluginproto.OnlineResult[online.CommentReceipt]
			err := host.Call(ctx, "provider.online.postTrackComment", post, &receipt)
			if err != nil || receipt.Context != scope || receipt.Value.ID != "100" || client.sent.Load() != 1 {
				t.Fatal(receipt, err, client.sent.Load())
			}
		})
	}
}
