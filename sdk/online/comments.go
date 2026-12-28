package online

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
)

// CommentQuery 的游标只适用于同一账号、曲目、排序和分页大小。
type CommentQuery struct {
	ExternalID string `json:"externalId"`
	Sort       string `json:"sort"`
	Cursor     string `json:"cursor,omitempty"`
	Limit      int    `json:"limit"`
}

// CommentPost 必须绑定用户看到的账号和登录代次，插件在发送前再次核对。
type CommentPost struct {
	ExternalID      string `json:"externalId"`
	AccountID       string `json:"accountId"`
	AccountRevision string `json:"accountRevision"`
	Content         string `json:"content"`
	ReplyTo         string `json:"replyTo,omitempty"`
}

type CommentPage struct {
	Items      []Comment `json:"items"`
	Total      int64     `json:"total"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

type Comment struct {
	ID        string        `json:"id"`
	Author    CommentAuthor `json:"author"`
	Content   string        `json:"content"`
	TimeMS    int64         `json:"timeMs"`
	LikeCount int64         `json:"likeCount"`
	ReplyTo   *CommentQuote `json:"replyTo,omitempty"`
}

type CommentAuthor struct {
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl,omitempty"`
}

type CommentQuote struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// CommentReceipt 仅在上游明确确认提交后返回，平台可能不提供新编号。
type CommentReceipt struct {
	ID string `json:"id,omitempty"`
}

func (q CommentQuery) Validate() error {
	if !ValidExternalID(q.ExternalID) || (q.Sort != "hot" && q.Sort != "latest") ||
		q.Limit < 1 || q.Limit > MaxPageItems || !validCommentCursor(q.Cursor) {
		return fault.Fail("INVALID_ARGUMENT", "Invalid comment query")
	}
	return nil
}

func validCommentCursor(s string) bool {
	return len(s) <= 2048 && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func validCommentText(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' })
}

func (p CommentPost) Capability() string {
	if p.ReplyTo != "" {
		return "comments.reply"
	}
	return "comments.post"
}

func (p CommentPost) Validate() error {
	if !ValidExternalID(p.ExternalID) || !validText(p.AccountID) || len(p.AccountID) > 128 ||
		!validText(p.AccountRevision) || len(p.AccountRevision) > 128 ||
		!validCommentText(p.Content, 140) || p.ReplyTo != "" && !ValidExternalID(p.ReplyTo) {
		return fault.Fail("INVALID_ARGUMENT", "Invalid comment submission")
	}
	return nil
}

func (r CommentReceipt) Validate() error {
	if r.ID != "" && !ValidExternalID(r.ID) {
		return invalidResult()
	}
	return nil
}

func (p CommentPage) Validate(limit int) error {
	if limit < 1 || limit > MaxPageItems || p.Items == nil || len(p.Items) > limit ||
		p.Total < 0 || !validCommentCursor(p.NextCursor) || p.NextCursor != "" && len(p.Items) == 0 {
		return invalidResult()
	}
	seen := make(map[string]bool, len(p.Items))
	for _, c := range p.Items {
		if !ValidExternalID(c.ID) || seen[c.ID] || !validText(c.Author.Name) || !validCommentText(c.Content, 4096) ||
			c.TimeMS <= 0 || c.TimeMS > 253402300799999 || c.LikeCount < 0 {
			return invalidResult()
		}
		if q := c.ReplyTo; q != nil && (!ValidExternalID(q.ID) || q.ID == c.ID || !validText(q.Name) || !validCommentText(q.Content, 4096)) {
			return invalidResult()
		}
		seen[c.ID] = true
	}
	return nil
}

// ValidateComments 在 Worker 和宿主两侧独立校验头像地址和翻页进度。
func ValidateComments(policy ResourcePolicy, page CommentPage, query CommentQuery) error {
	if page.Validate(query.Limit) != nil || page.NextCursor != "" && page.NextCursor == query.Cursor {
		return invalidResult()
	}
	for _, c := range page.Items {
		if c.Author.AvatarURL != "" && !validImageReference(policy, &c.Author.AvatarURL) {
			return invalidResult()
		}
	}
	return nil
}
