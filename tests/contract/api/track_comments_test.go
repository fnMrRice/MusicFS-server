package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/plugins/commentavatars"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

type commentProvider struct {
	onlinehost.Provider
	descriptor  pluginproto.OnlineDescriptor
	view        online.AccountView
	queries     []online.CommentQuery
	posts       []online.CommentPost
	changeLogin bool
	writeError  error
}

func (p *commentProvider) Descriptor() pluginproto.OnlineDescriptor { return p.descriptor }

func (p *commentProvider) PlatformSession(context.Context) (online.AccountView, error) {
	return p.view, nil
}

func (p *commentProvider) TrackComments(_ context.Context, q online.CommentQuery) (online.CommentPage, error) {
	p.queries = append(p.queries, q)
	if p.changeLogin {
		p.view.Revision = "changed"
	}
	return online.CommentPage{Total: 2, NextCursor: "next", Items: []online.Comment{{
		ID: "123456789123456789", Author: online.CommentAuthor{Name: "Reader", AvatarURL: "https://p1.music.126.net/reader.jpg"},
		Content: "Sounds good!", TimeMS: 1700000000000, LikeCount: 12,
		ReplyTo: &online.CommentQuote{ID: "300", Name: "Other", Content: "How is the mix?"},
	}}}, nil
}

func (p *commentProvider) PostTrackComment(_ context.Context, post online.CommentPost) (online.CommentReceipt, error) {
	p.posts = append(p.posts, post)
	return online.CommentReceipt{ID: "777"}, p.writeError
}

const commentInstance = "7fe223d0-a3bd-5e87-87f8-305dc26d9041"
const commentPath = "/online-instances/" + commentInstance + "/tracks/42/comments"

func commentRuntime() (onlinehost.Runtime, *commentProvider) {
	p := &commentProvider{descriptor: onlineplugins.Describe(online.Netease), view: online.AccountView{
		State: "signedIn", AccountID: "99", Revision: "login-1", DisplayName: "Writer", AvatarURL: "https://p2.music.126.net/writer.jpg",
	}}
	return onlinehost.Runtime{Provider: p, Platform: online.Netease, Owner: domain.LibraryScope, InstanceID: commentInstance, ConfigRevision: "ready", Enabled: true}, p
}

func TestTrackCommentsHTTP(t *testing.T) {
	server, store, cookie := libraryHTTP(t)
	r, p := commentRuntime()
	host, err := onlinehost.New([]onlinehost.Runtime{r})
	if err != nil {
		t.Fatal(err)
	}
	server.RegisterTrackComments(host, store, commentavatars.New())
	publish := func(owner string) string {
		t.Helper()
		track, err := store.PublishOnlineTrack(t.Context(), owner, commentInstance, online.Track{ExternalID: "42", Title: "Title"})
		if err != nil {
			t.Fatal(err)
		}
		return "/source-tracks/" + track.ID + "/comment-sources"
	}
	request := func(path, body string, auth, csrf bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		if auth {
			req.AddCookie(cookie)
		}
		if csrf {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: expected %d, got %d %s", method, path, want, w.Code, w.Body.String())
		}
		return w
	}
	request(publish("other"), "", true, false, 404)
	sources := request(publish(domain.LibraryScope), "", true, false, 200)
	testkit.ValidateHTTP(t, "CommentSources", sources.Body.Bytes())
	if !strings.Contains(sources.Body.String(), `"externalId":"42"`) {
		t.Fatal(sources.Body.String())
	}
	request(commentPath, "", false, false, 401)
	for _, q := range []string{"?sort=", "?sort=popular", "?sort=hot&sort=latest", "?cursor=", "?limit=51", "?accountId=other"} {
		request(commentPath+q, "", true, false, 400)
	}
	w := request(commentPath, "", true, false, 200)
	testkit.ValidateHTTP(t, "CommentPage", w.Body.Bytes())
	var page onlinehost.Comments
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Account == nil || !page.CanPost || !page.CanReply ||
		page.Account.DisplayName != "Writer" || len(page.Items) != 1 || page.Items[0].ReplyTo == nil ||
		!strings.HasPrefix(page.Account.AvatarURL, "/api/v1/comment-avatars/") || page.Account.AvatarURL == page.Items[0].Author.AvatarURL ||
		strings.Contains(w.Body.String(), "126.net") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(w.Body.String(), err)
	}
	request(strings.TrimPrefix(page.Account.AvatarURL, "/api/v1"), "", false, false, 401)
	request(commentPath+"?sort=latest&cursor=offset&limit=12", "", true, false, 200)
	if len(p.queries) != 2 || p.queries[0].Sort != "hot" || p.queries[1] != (online.CommentQuery{ExternalID: "42", Sort: "latest", Cursor: "offset", Limit: 12}) {
		t.Fatal(p.queries)
	}
	const body = `{"accountId":"99","accountRevision":"login-1","content":"评论 🌙"}`
	const reply = `{"accountId":"99","accountRevision":"login-1","content":"Thanks","replyTo":"123456789123456789"}`
	testkit.ValidateHTTP(t, "CommentPost", []byte(reply))
	request(commentPath, body, false, true, 401)
	request(commentPath, body, true, false, 403)
	request(commentPath, strings.Replace(body, "login-1", "old", 1), true, true, 409)
	request(commentPath, strings.Replace(body, "99", "123", 1), true, true, 409)
	for _, bad := range []string{`"replyTo":""`, `"replyTo":null`, `"externalId":"16"`, `"replyTo":"../test"`} {
		request(commentPath, strings.TrimSuffix(body, "}")+","+bad+"}", true, true, 400)
	}
	request(commentPath, strings.Replace(body, "评论 🌙", strings.Repeat("月", 141), 1), true, true, 400)
	testkit.ValidateHTTP(t, "CommentReceipt", request(commentPath, body, true, true, 200).Body.Bytes())
	request(commentPath, reply, true, true, 200)
	if len(p.posts) != 2 || p.posts[0].ExternalID != "42" || p.posts[0].Content != "评论 🌙" || p.posts[0].ReplyTo != "" || p.posts[1].ReplyTo != "123456789123456789" {
		t.Fatal(p.posts)
	}
	p.writeError = domain.Fail("TEMPORARY_FAILURE", "Response lost")
	request(commentPath, body, true, true, 503)
	if len(p.posts) != 3 {
		t.Fatal("Comment was retried")
	}
	p.changeLogin = true
	request(commentPath, "", true, false, 409)
	p.view = online.AccountView{State: "signedOut"}
	request(commentPath, "", true, false, 403)
	request(commentPath, body, true, true, 403)
}

func TestTrackCommentSourceSwitchingAndPermissions(t *testing.T) {
	first, p := commentRuntime()
	second, q := commentRuntime()
	second.InstanceID = "db019d81-1fbb-528c-a9f7-9c47006844a2"
	second.Platform = "secondary"
	q.descriptor.Platform = second.Platform
	q.descriptor.Plugin.ID = pluginproto.OnlinePluginID(second.Platform)
	q.descriptor.Capabilities = online.DeclareCapabilities("comments.list", "comments.post")
	q.view.DisplayName = "Second"
	host, err := onlinehost.New([]onlinehost.Runtime{first, second})
	if err != nil {
		t.Fatal(err)
	}
	sources := []music.Source{
		{SourceTrackID: "local", InstanceID: "local", SourceID: "42"},
		{SourceTrackID: "first", InstanceID: first.InstanceID, SourceID: "42"},
		{SourceTrackID: "other", InstanceID: second.InstanceID, SourceID: "43"},
		{SourceTrackID: "duplicate", InstanceID: first.InstanceID, SourceID: "42"},
	}
	ctx := t.Context()
	items, err := host.CommentSources(ctx, first.Owner, "other", sources)
	if err != nil || len(items) != 2 || items[0].Platform != "secondary" || items[1].ExternalID != "42" {
		t.Fatal(items, err)
	}
	query := online.CommentQuery{ExternalID: "43", Sort: "hot", Limit: 10}
	page, err := host.TrackComments(ctx, first.Owner, second.InstanceID, query)
	if err != nil || page.CanReply || !page.CanPost || len(p.queries) != 0 || len(q.queries) != 1 {
		t.Fatal(page, err)
	}
	post := online.CommentPost{AccountID: q.view.AccountID, AccountRevision: q.view.Revision, ExternalID: "43", Content: "OK", ReplyTo: "123"}
	if _, err = host.PostTrackComment(ctx, first.Owner, second.InstanceID, post); err == nil || len(q.posts) != 0 {
		t.Fatal("Unsupported reply was sent")
	}
	host, err = onlinehost.New([]onlinehost.Runtime{first}, onlinehost.WithCommentPosting(false))
	if err != nil {
		t.Fatal(err)
	}
	page, err = host.TrackComments(ctx, first.Owner, first.InstanceID, query)
	if err != nil || page.CanPost || page.CanReply {
		t.Fatal(page, err)
	}
	post.ReplyTo = ""
	if _, err = host.PostTrackComment(ctx, first.Owner, first.InstanceID, post); err == nil || len(p.posts) != 0 {
		t.Fatal("Read-only mode allowed posting")
	}
}
