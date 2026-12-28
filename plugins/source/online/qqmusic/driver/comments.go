package driver

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
)

// 曲库和搜索使用 MID，评论服务只接受数字歌曲编号。账号锁内只保留最近一次核对的映射。
type commentSong struct {
	mid, id, revision string
	expires           time.Time
}

func (c *Client) commentRPC(ctx context.Context, module, method string, param map[string]any, dst any) error {
	if err := c.WaitForMetadata(ctx); err != nil {
		return err
	}
	if err := c.Admit(ctx); err != nil {
		return err
	}
	return c.RPC(ctx, c.Secret, module, method, param, dst)
}

func (c *Client) commentSongID(ctx context.Context, mid string) (string, error) {
	if !songMID.MatchString(mid) {
		return "", fault.Fail("INVALID_ARGUMENT", "Invalid QQ Music track MID")
	}
	if s := c.lastSong; s.mid == mid && s.revision == c.View.Revision && time.Now().Before(s.expires) {
		return s.id, nil
	}
	var detail struct {
		Track struct {
			ID  json.Number `json:"id"`
			MID string      `json:"mid"`
		} `json:"track_info"`
	}
	params := map[string]any{"song_mid": mid, "song_id": 0, "song_type": 0}
	if err := c.commentRPC(ctx, "music.pf_song_detail_svr", "get_song_detail_yqq", params, &detail); err != nil {
		return "", err
	}
	id := detail.Track.ID.String()
	if detail.Track.MID != mid || !numericID.MatchString(id) {
		return "", online.UpstreamInvalid()
	}
	c.lastSong = commentSong{mid: mid, id: id, revision: c.View.Revision, expires: time.Now().Add(5 * time.Minute)}
	return id, nil
}

// CmId 中的 ! 和 * 不属于通用编号字符集。保留原始大小写，绑定歌曲，回复时做可逆转换。
var qqCommentID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.!*-]{0,126}$`)
var escapeCommentID = strings.NewReplacer("!", ":1", "*", ":2")
var unescapeCommentID = strings.NewReplacer(":1", "!", ":2", "*")

func commentID(songID, raw string) string {
	if raw == "0" || !qqCommentID.MatchString(raw) {
		return ""
	}
	id := "q" + songID + "_" + escapeCommentID.Replace(raw)
	if !online.ValidExternalID(id) {
		return ""
	}
	return id
}

func (c *Client) PostTrackComment(ctx context.Context, post online.CommentPost) (online.CommentReceipt, error) {
	var empty online.CommentReceipt
	id, err := c.commentSongID(ctx, post.ExternalID)
	if err != nil {
		return empty, err
	}
	params := map[string]any{"BizType": 1, "BizId": id, "Content": post.Content}
	if post.ReplyTo != "" {
		raw := unescapeCommentID.Replace(strings.TrimPrefix(post.ReplyTo, "q"+id+"_"))
		if commentID(id, raw) != post.ReplyTo {
			return empty, fault.Fail("INVALID_ARGUMENT", "Invalid QQ Music reply target")
		}
		params["RepliedCmId"] = raw
	}
	var result struct {
		SubCode   *int
		AddedCmId string
		VerifyURL string
	}
	// 平台可能在外层返回成功后要求验证。只发送一次，未获得新编号时不报告成功。
	if err := c.commentRPC(ctx, "music.globalComment.CommentWriteServer", "AddComment", params, &result); err != nil {
		return empty, err
	}
	if result.VerifyURL != "" {
		return empty, fault.Fail("RISK_CONTROL", "QQ Music requires verification")
	}
	if err := c.rpcError(result.SubCode); err != nil {
		return empty, err
	}
	added := commentID(id, result.AddedCmId)
	if added == "" || added == post.ReplyTo {
		return empty, online.UpstreamInvalid()
	}
	return online.CommentReceipt{ID: added}, nil
}
