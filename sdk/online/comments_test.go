package online_test

import (
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

func TestCommentRequests(t *testing.T) {
	for _, sort := range []string{"hot", "latest"} {
		q := online.CommentQuery{ExternalID: "42", Sort: sort, Limit: 50, Cursor: strings.Repeat("a", 2048)}
		if err := q.Validate(); err != nil {
			t.Fatal(err)
		}
		for _, mutate := range []func(*online.CommentQuery){
			func(q *online.CommentQuery) { q.ExternalID = "../42" },
			func(q *online.CommentQuery) { q.Sort = "random" },
			func(q *online.CommentQuery) { q.Limit = 0 },
			func(q *online.CommentQuery) { q.Limit = 51 },
			func(q *online.CommentQuery) { q.Cursor += "b" },
			func(q *online.CommentQuery) { q.Cursor = "a\nb" },
		} {
			bad := q
			mutate(&bad)
			if bad.Validate() == nil {
				t.Fatalf("accepted an invalid query: %+v", bad)
			}
		}
	}
	post := online.CommentPost{ExternalID: "42", AccountID: "user", AccountRevision: "session", Content: strings.Repeat("🎵", 138) + "\n好"}
	if post.Validate() != nil || post.Capability() != "comments.post" {
		t.Fatal("rejected a 140 character comment")
	}
	post.ReplyTo = "1"
	if post.Validate() != nil || post.Capability() != "comments.reply" {
		t.Fatal("rejected a reply")
	}
	for _, mutate := range []func(*online.CommentPost){
		func(p *online.CommentPost) { p.ExternalID = " " },
		func(p *online.CommentPost) { p.AccountID = "" },
		func(p *online.CommentPost) { p.AccountRevision = "" },
		func(p *online.CommentPost) { p.ReplyTo = "invalid id" },
		func(p *online.CommentPost) { p.Content += "!" },
		func(p *online.CommentPost) { p.Content = " \n" },
		func(p *online.CommentPost) { p.Content = "a\x00b" },
	} {
		bad := post
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatalf("accepted an invalid submission: %+v", bad)
		}
	}
}

func TestValidateComments(t *testing.T) {
	policy := online.ResourcePolicy{ImageHosts: []string{"images.example.org"}}
	query := online.CommentQuery{ExternalID: "42", Sort: "latest", Limit: 2, Cursor: "page1"}
	page := func() online.CommentPage {
		c := online.Comment{
			ID: "2", Content: "line 1\nline 2", TimeMS: 1738904500000,
			Author:  online.CommentAuthor{Name: "A", AvatarURL: "https://images.example.org/a.jpg"},
			ReplyTo: &online.CommentQuote{ID: "1", Name: "B", Content: "reply"},
		}
		return online.CommentPage{Items: []online.Comment{c}, Total: 10, NextCursor: "page2"}
	}
	if err := online.ValidateComments(policy, page(), query); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*online.CommentPage){
		func(p *online.CommentPage) { p.Items = nil },
		func(p *online.CommentPage) { p.Items = []online.Comment{} },
		func(p *online.CommentPage) { p.Items = append(p.Items, p.Items[0]) },
		func(p *online.CommentPage) { p.NextCursor = query.Cursor },
		func(p *online.CommentPage) { p.Total = -1 },
		func(p *online.CommentPage) { p.Items[0].Author.Name = "a\nb" },
		func(p *online.CommentPage) { p.Items[0].Author.AvatarURL = "https://outside.example.org/b.jpg" },
		func(p *online.CommentPage) { p.Items[0].Author.AvatarURL = "http://images.example.org/b.jpg" },
		func(p *online.CommentPage) { p.Items[0].ReplyTo.ID = "2" },
		func(p *online.CommentPage) { p.Items[0].TimeMS = 0 },
		func(p *online.CommentPage) { p.Items[0].LikeCount = -1 },
	} {
		bad := page()
		mutate(&bad)
		if online.ValidateComments(policy, bad, query) == nil {
			t.Fatalf("accepted an invalid page: %+v", bad)
		}
	}
}
