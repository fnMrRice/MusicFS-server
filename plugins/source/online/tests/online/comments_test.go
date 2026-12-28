package online_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	plugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

func TestCommentCapabilitiesByPlatform(t *testing.T) {
	for _, platform := range []string{online.Netease, online.QQMusic, online.AppleMusic, online.Bilibili} {
		supported := map[string]bool{}
		for _, capability := range plugins.Describe(platform).Capabilities {
			supported[capability.Name] = capability.Supported
		}
		if platform == online.QQMusic && (!supported["search.tracks"] || supported["stream.resolve"]) {
			t.Fatal("QQ Music comments must be reachable through search without enabling playback")
		}
		for _, name := range []string{"comments.list", "comments.post", "comments.reply"} {
			if supported[name] != (platform == online.Netease || platform == online.QQMusic) {
				t.Errorf("unexpected %s capability on %s", name, platform)
			}
		}
	}
}

func TestTrackCommentsRejectInvalidOrUnrelatedData(t *testing.T) {
	const row = `{"commentId":1,"time":1711111111111,"user":{"nickname":"A"},"content":"Message","threadId":"R_SO_4_42"}`
	for name, body := range map[string]string{
		"empty with more": `{"code":200,"data":{"comments":[],"totalCount":1,"hasMore":true}}`,
		"missing data":    `{"code":200}`,
		"other song":      `{"code":200,"data":{"comments":[` + strings.Replace(row, "R_SO_4_42", "R_SO_4_43", 1) + `],"totalCount":1,"hasMore":false}}`,
		"repeated row":    `{"code":200,"data":{"comments":[` + row + `,` + row + `],"totalCount":2,"hasMore":false}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := scoped(t, online.Netease, response(body))
			_, err := c.TrackComments(context.Background(), online.CommentQuery{ExternalID: "42", Sort: "latest", Limit: 2})
			expectCode(t, err, "TEMPORARY_FAILURE")
		})
	}
}

func TestCommentsExpireSessionWithoutFurtherNetworkAccess(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c := scoped(t, online.Netease, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(`{"code":301}`).RoundTrip(r)
	}))
	ctx := context.Background()
	view, err := c.PlatformSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	post := online.CommentPost{AccountID: view.AccountID, AccountRevision: view.Revision, ExternalID: "42", Content: "hello"}
	_, err = c.PostTrackComment(ctx, post)
	expectCode(t, err, "PLATFORM_AUTH_REQUIRED")
	_, err = c.TrackComments(ctx, online.CommentQuery{ExternalID: "42", Sort: "hot", Limit: 3})
	expectCode(t, err, "PLATFORM_AUTH_REQUIRED")
	if calls.Load() != 1 {
		t.Fatal("expired session reached the platform")
	}
}
