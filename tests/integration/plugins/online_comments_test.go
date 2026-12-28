package plugins_test

import (
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/plugins/commentavatars"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
)

func TestCommentWorkerUsesCurrentAccountAndCachedAvatarPaths(t *testing.T) {
	cfg := onlineConfig(t, "", online.Netease)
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
	q := online.CommentQuery{ExternalID: "42", Sort: "hot", Limit: 20}
	page, err := host.TrackComments(ctx, cfg.UserID, cfg.InstanceID, q)
	if err != nil || len(page.Items) != 1 || page.Account == nil || !page.CanReply || !page.CanPost {
		t.Fatalf("Expected a writable thread: %+v %v", page, err)
	}
	page.RegisterAvatars(commentavatars.New().Register)
	for _, avatar := range []string{page.Account.AvatarURL, page.Items[0].Author.AvatarURL} {
		if !strings.HasPrefix(avatar, "/api/v1/comment-avatars/") {
			t.Fatal("Missing avatar reference")
		}
	}
	post := online.CommentPost{ExternalID: q.ExternalID, AccountID: page.Account.AccountID,
		AccountRevision: page.Account.Revision, Content: "Reply", ReplyTo: page.Items[0].ID}
	receipt, err := host.PostTrackComment(ctx, cfg.UserID, cfg.InstanceID, post)
	if err != nil || receipt.ID != "100" {
		t.Fatal(receipt, err)
	}
	if _, err := w.PlatformAccount(ctx, online.AccountRequest{Action: "logout"}); err != nil {
		t.Fatal(err)
	}
	_, err = host.PostTrackComment(ctx, cfg.UserID, cfg.InstanceID, post)
	onlineExpect(t, err, "PLATFORM_AUTH_REQUIRED")
}
