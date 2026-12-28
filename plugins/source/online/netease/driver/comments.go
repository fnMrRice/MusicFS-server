package driver

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

type commentUser struct {
	Name      string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
}

type commentRow struct {
	ID       json.Number `json:"commentId"`
	ThreadID string      `json:"threadId"`
	User     commentUser `json:"user"`
	Content  string      `json:"content"`
	TimeMS   int64       `json:"time"`
	Likes    int64       `json:"likedCount"`
	Replies  []struct {
		ID      json.Number `json:"beRepliedCommentId"`
		User    commentUser `json:"user"`
		Content string      `json:"content"`
	} `json:"beReplied"`
}

type commentList struct {
	Code *int `json:"code"`
	Data struct {
		Comments []commentRow `json:"comments"`
		Total    *int64       `json:"totalCount"`
		HasMore  *bool        `json:"hasMore"`
	} `json:"data"`
}

var commentWhitespace = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ")

func (c *Client) comment(row commentRow, thread string) (online.Comment, error) {
	if !numericID.MatchString(row.ID.String()) || row.ThreadID != "" && row.ThreadID != thread {
		return online.Comment{}, upstreamInvalid()
	}
	item := online.Comment{
		ID: row.ID.String(), Content: commentWhitespace.Replace(row.Content), TimeMS: row.TimeMS, LikeCount: row.Likes,
		Author: online.CommentAuthor{Name: strings.TrimSpace(row.User.Name), AvatarURL: c.AvatarURL(row.User.AvatarURL)},
	}
	if len(row.Replies) != 0 {
		// 原评论已删除或不可见时，平台可能仅返回一条没有正文的占位记录。
		parent := row.Replies[0]
		name := strings.TrimSpace(parent.User.Name)
		if numericID.MatchString(parent.ID.String()) && name != "" && strings.TrimSpace(parent.Content) != "" {
			item.ReplyTo = &online.CommentQuote{ID: parent.ID.String(), Name: name, Content: commentWhitespace.Replace(parent.Content)}
		}
	}
	return item, nil
}

func (c *Client) TrackComments(ctx context.Context, q online.CommentQuery) (online.CommentPage, error) {
	if !numericID.MatchString(q.ExternalID) {
		return online.CommentPage{}, fault.Fail("INVALID_ARGUMENT", "Invalid track identity")
	}
	binding := SearchRequest{Kind: "comments." + q.Sort, Query: q.ExternalID, Limit: q.Limit, Cursor: q.Cursor}
	token, err := c.ReadCursorToken(binding)
	if err != nil {
		return online.CommentPage{}, err
	}
	// 游标保存已读的页数。热门排序按页计算偏移，时间排序沿用上一页末条评论的毫秒时间。
	sortType, cursor := "2", "normalHot#"+strconv.Itoa(token.Offset*q.Limit)
	if q.Sort == "latest" {
		sortType, cursor = "3", "0"
		if token.Offset > 0 {
			cursor = token.Version
		}
	}
	thread := "R_SO_4_" + q.ExternalID
	params := url.Values{
		"threadId": {thread}, "pageNo": {strconv.Itoa(token.Offset + 1)}, "showInner": {"true"},
		"pageSize": {strconv.Itoa(q.Limit)}, "cursor": {cursor}, "sortType": {sortType},
	}
	var response commentList
	if err := c.WaitForMetadata(ctx); err != nil {
		return online.CommentPage{}, err
	}
	if err := c.Get(ctx, "/api/v2/resource/comments", params, &response); err != nil {
		return online.CommentPage{}, err
	}
	if response.Code == nil {
		return online.CommentPage{}, upstreamInvalid()
	}
	if err := c.BusinessError(*response.Code, 200); err != nil {
		return online.CommentPage{}, err
	}
	data := response.Data
	if data.Comments == nil || len(data.Comments) > q.Limit || data.Total == nil || data.HasMore == nil {
		return online.CommentPage{}, upstreamInvalid()
	}
	page := online.CommentPage{Items: make([]online.Comment, 0, len(data.Comments)), Total: *data.Total}
	for _, row := range data.Comments {
		item, err := c.comment(row, thread)
		if err != nil {
			return online.CommentPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if *data.HasMore {
		if len(page.Items) == 0 {
			return online.CommentPage{}, upstreamInvalid()
		}
		if token.Offset+1 >= 10000 {
			return online.CommentPage{}, fault.Fail("UNSUPPORTED", "Comment paging limit reached")
		}
		version := ""
		if q.Sort == "latest" {
			version = strconv.FormatInt(page.Items[len(page.Items)-1].TimeMS, 10)
			if version == token.Version {
				return online.CommentPage{}, fault.Fail("CURSOR_EXPIRED", "Comment page did not advance")
			}
		}
		page.NextCursor = c.WriteVersionCursor(binding, token.Offset+1, version)
	}
	if err := page.Validate(q.Limit); err != nil {
		return online.CommentPage{}, upstreamInvalid()
	}
	return page, nil
}

func (c *Client) PostTrackComment(ctx context.Context, p online.CommentPost) (online.CommentReceipt, error) {
	if !numericID.MatchString(p.ExternalID) || p.ReplyTo != "" && !numericID.MatchString(p.ReplyTo) {
		return online.CommentReceipt{}, fault.Fail("INVALID_ARGUMENT", "Invalid track or comment identity")
	}
	thread := "R_SO_4_" + p.ExternalID
	params := url.Values{"threadId": {thread}, "content": {p.Content}}
	path := "/api/resource/comments/add"
	if p.ReplyTo != "" {
		path = "/api/resource/comments/reply"
		params.Set("commentId", p.ReplyTo)
	}
	var response struct {
		Code    *int `json:"code"`
		Comment struct {
			ID       json.Number `json:"commentId"`
			ThreadID string      `json:"threadId"`
		} `json:"comment"`
	}
	if err := c.WaitForMetadata(ctx); err != nil {
		return online.CommentReceipt{}, err
	}
	// 服务端可能已接收评论，即使响应丢失也不能自动重发。
	if err := c.Get(ctx, path, params, &response); err != nil {
		return online.CommentReceipt{}, err
	}
	if response.Code == nil {
		return online.CommentReceipt{}, upstreamInvalid()
	}
	if err := c.BusinessError(*response.Code, 200); err != nil {
		return online.CommentReceipt{}, err
	}
	id := response.Comment.ID.String()
	if id != "" && !numericID.MatchString(id) || response.Comment.ThreadID != "" && response.Comment.ThreadID != thread {
		return online.CommentReceipt{}, upstreamInvalid()
	}
	return online.CommentReceipt{ID: id}, nil
}
