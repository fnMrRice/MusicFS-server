package pluginhost

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

func (w *OnlineWorker) TrackComments(ctx context.Context, q online.CommentQuery) (online.CommentPage, error) {
	policy := w.descriptor.Resources
	if q.Validate() != nil || online.ReferenceURL(policy.Tracks, q.ExternalID) == "" {
		return online.CommentPage{}, domain.Fail("INVALID_ARGUMENT", "Invalid comment query")
	}
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.CommentPage{}, err
	}
	request := pluginproto.OnlineCommentQuery{Context: scope, CommentQuery: q}
	page, err := onlineCall[online.CommentPage](ctx, w, "provider.online.trackComments", scope, request)
	if err == nil {
		err = online.ValidateComments(policy, page, q)
	}
	if err != nil {
		return online.CommentPage{}, err
	}
	return page, nil
}

func (w *OnlineWorker) PostTrackComment(ctx context.Context, p online.CommentPost) (online.CommentReceipt, error) {
	if p.Validate() != nil || online.ReferenceURL(w.descriptor.Resources.Tracks, p.ExternalID) == "" {
		return online.CommentReceipt{}, domain.Fail("INVALID_ARGUMENT", "Invalid comment submission")
	}
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.CommentReceipt{}, err
	}
	// 回执可以不含编号，但不能把缺失或为 null 的结果判为发送成功。
	request := pluginproto.OnlineCommentPost{Context: scope, CommentPost: p}
	receipt, err := onlineCall[*online.CommentReceipt](ctx, w, "provider.online.postTrackComment", scope, request)
	if err != nil {
		return online.CommentReceipt{}, err
	}
	if receipt == nil || receipt.Validate() != nil {
		return online.CommentReceipt{}, domain.Fail("PROTOCOL_MISMATCH", "Invalid comment receipt")
	}
	return *receipt, nil
}
