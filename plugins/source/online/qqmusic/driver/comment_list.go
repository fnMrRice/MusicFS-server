package driver

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

type commentRow struct {
	ID                    string `json:"CmId"`
	Nick, Avatar, Content string
	SongID                json.Number `json:"SongId"`
	PubTime, PraiseNum    int64
	SeqNo                 string
	Pic                   string
	RepliedComments       []struct {
		ID            string `json:"CmId"`
		Nick, Content string
	}
}

type commentResult struct {
	SubCode      *int
	AllowComment *int
	TotalCmNum   *int64
	CommentList  struct {
		Total    *int64
		HasMore  *int
		Comments []commentRow
	}
}

func commentText(raw string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ReplaceAll(raw, "\r\n", "\n"))
}

func (c *Client) comment(id string, r commentRow) (online.Comment, error) {
	if song := r.SongID.String(); song != "" && song != "0" && song != id {
		return online.Comment{}, online.UpstreamInvalid()
	}
	if r.PubTime <= 0 || r.PubTime > 253402300799 {
		return online.Comment{}, online.UpstreamInvalid()
	}
	item := online.Comment{
		ID: commentID(id, r.ID), TimeMS: r.PubTime * 1000, LikeCount: r.PraiseNum,
		Author:  online.CommentAuthor{Name: strings.TrimSpace(r.Nick), AvatarURL: c.AvatarURL(r.Avatar)},
		Content: commentText(r.Content),
	}
	// 平台允许纯空格昵称及无正文的媒体评论。单条缺少展示文字时仍保留其真实编号与翻页位置。
	if item.Author.Name == "" || strings.ContainsFunc(item.Author.Name, unicode.IsControl) {
		item.Author.Name = "QQ 音乐用户"
	}
	if strings.TrimSpace(item.Content) == "" {
		item.Content = "[无文字内容]"
		if r.Pic != "" {
			item.Content = "[图片]"
		}
	}
	if len(r.RepliedComments) != 0 {
		parent := r.RepliedComments[0]
		pid, name, content := commentID(id, parent.ID), strings.TrimSpace(parent.Nick), commentText(parent.Content)
		if pid != "" && pid != item.ID && name != "" && !strings.ContainsFunc(name, unicode.IsControl) && strings.TrimSpace(content) != "" {
			item.ReplyTo = &online.CommentQuote{ID: pid, Name: name, Content: content}
		}
	}
	return item, nil
}

func (c *Client) TrackComments(ctx context.Context, q online.CommentQuery) (online.CommentPage, error) {
	var empty online.CommentPage
	binding := online.SearchRequest{Kind: "comments." + q.Sort, Query: q.ExternalID, Limit: q.Limit, Cursor: q.Cursor}
	token, err := c.ReadCursorToken(binding)
	if err != nil {
		return empty, err
	}
	id, err := c.commentSongID(ctx, q.ExternalID)
	if err != nil {
		return empty, err
	}
	// 平台单页最多 25 条。热门首屏还可能附带一条置顶，保持各页请求大小一致以免翻页漏项。
	pageNo := token.Offset / q.Limit
	size := min(q.Limit, 25)
	method := "GetHotCommentList"
	params := map[string]any{"BizType": 1, "BizId": id, "PageNum": pageNo, "LastCommentSeqNo": token.Version, "PicEnable": 1}
	if q.Sort == "latest" {
		method = "GetNewCommentList"
		params["SelfSeeEnable"], params["HashTagID"], params["AudioEnable"] = 1, "", 1
	} else {
		size = min(max(q.Limit-1, 1), 25)
		params["HotType"], params["WithAirborne"] = 1, 0
	}
	params["PageSize"] = size
	var data commentResult
	if err := c.commentRPC(ctx, "music.globalComment.CommentRead", method, params, &data); err != nil {
		return empty, err
	}
	if err := c.rpcError(data.SubCode); err != nil {
		return empty, err
	}
	if data.AllowComment != nil && *data.AllowComment == 0 {
		return empty, fault.Fail("ACCESS_DENIED", "Comments are disabled on this QQ Music track")
	}
	list := data.CommentList
	if list.Total == nil || *list.Total < 0 || list.HasMore == nil || (*list.HasMore != 0 && *list.HasMore != 1) ||
		list.Comments == nil || len(list.Comments) > size && !(q.Sort == "hot" && pageNo == 0 && len(list.Comments) == size+1) {
		return empty, online.UpstreamInvalid()
	}
	if len(list.Comments) > q.Limit {
		// 单条请求无法同时容纳额外置顶和常规结果。
		list.Comments = list.Comments[1:]
	}
	page := online.CommentPage{Items: make([]online.Comment, 0, len(list.Comments)), Total: *list.Total}
	if data.TotalCmNum != nil {
		page.Total = *data.TotalCmNum
	}
	for _, row := range list.Comments {
		item, err := c.comment(id, row)
		if err != nil {
			return empty, err
		}
		page.Items = append(page.Items, item)
	}
	if *list.HasMore == 1 {
		if len(list.Comments) == 0 {
			return empty, online.UpstreamInvalid()
		}
		next := token.Offset + q.Limit
		if next >= 10000 {
			return empty, fault.Fail("UNSUPPORTED", "Comment paging limit reached")
		}
		seq := ""
		if q.Sort == "latest" {
			seq = list.Comments[len(list.Comments)-1].SeqNo
			if !numericID.MatchString(seq) || seq == token.Version {
				return empty, online.UpstreamInvalid()
			}
		}
		page.NextCursor = c.WriteVersionCursor(binding, next, seq)
	}
	if page.Validate(q.Limit) != nil {
		return empty, online.UpstreamInvalid()
	}
	return page, nil
}
