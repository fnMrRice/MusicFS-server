package onlinehost

import (
	"context"
	"slices"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
)

type CommentSource struct {
	InstanceID   string `json:"instanceId"`
	ExternalID   string `json:"externalId"`
	Platform     string `json:"platform"`
	PluginID     string `json:"pluginId"`
	Name         string `json:"name"`
	Availability string `json:"availability"`
}

type CommentAccount struct {
	AccountID   string `json:"accountId"`
	Revision    string `json:"revision"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
}

type Comments struct {
	online.CommentPage
	Account  *CommentAccount `json:"account,omitempty"`
	CanPost  bool            `json:"canPost"`
	CanReply bool            `json:"canReply"`
	hosts    []string
}

func WithCommentPosting(enabled bool) func(*Service) {
	return func(s *Service) { s.disableCommentPosting = !enabled }
}

func supportsComment(r Runtime, name string) bool {
	return slices.ContainsFunc(r.descriptor.Capabilities, func(c online.Capability) bool {
		return c.Name == name && c.Supported
	})
}

func commentTarget(r Runtime, id string) bool {
	return online.ValidExternalID(id) && online.ReferenceURL(r.descriptor.Resources.Tracks, id) != ""
}

// CommentSources 只使用曲库中已确认的来源关联。按需读取相关实例，避免校验无关账号。
func (s *Service) CommentSources(ctx context.Context, owner, preferred string, sources []music.Source) ([]CommentSource, error) {
	s.mu.RLock()
	runtimes := slices.Clone(s.runtimes)
	s.mu.RUnlock()
	instances := make(map[string]Runtime)
	for _, r := range runtimes {
		if r.Owner == owner && supportsComment(r, "comments.list") {
			instances[r.InstanceID] = r
		}
	}
	items := []CommentSource{}
	seen := make(map[[2]string]bool)
	status := make(map[string]Instance)
	for _, src := range sources {
		r, ok := instances[src.InstanceID]
		key := [2]string{src.InstanceID, src.SourceID}
		if !ok || seen[key] || !commentTarget(r, src.SourceID) ||
			src.PluginID != nil && *src.PluginID != pluginproto.OnlinePluginID(r.Platform) {
			continue
		}
		seen[key] = true
		instance, found := status[src.InstanceID]
		if !found {
			instance = s.runtimeInstance(ctx, r)
			status[src.InstanceID] = instance
		}
		if !slices.Contains(pluginproto.OnlineCapabilities(instance.OnlineDescriptor), "comments.list") {
			continue
		}
		name := instance.Name
		if alias := runtimeAlias(r); alias != "" && name != alias {
			name = alias + " · " + name
		}
		item := CommentSource{InstanceID: r.InstanceID, ExternalID: src.SourceID, PluginID: instance.PluginID,
			Platform: r.Platform, Name: name, Availability: instance.Availability}
		if src.SourceTrackID == preferred {
			items = slices.Insert(items, 0, item)
		} else {
			items = append(items, item)
		}
	}
	return items, ctx.Err()
}

// RegisterAvatars 在请求前后两次账号校验完成后登记图片，客户端只获得同源路径。
func (p *Comments) RegisterAvatars(register func(string, []string) string) {
	if p.Account != nil && p.Account.AvatarURL != "" {
		p.Account.AvatarURL = register(p.Account.AvatarURL, p.hosts)
	}
	p.Items = slices.Clone(p.Items)
	for i := range p.Items {
		if url := p.Items[i].Author.AvatarURL; url != "" {
			p.Items[i].Author.AvatarURL = register(url, p.hosts)
		}
	}
}

func (s *Service) TrackComments(ctx context.Context, owner, id string, q online.CommentQuery) (Comments, error) {
	if err := q.Validate(); err != nil {
		return Comments{}, err
	}
	return callWithAccount(ctx, s, owner, id, func(ctx context.Context, r Runtime, view online.AccountView) (Comments, error) {
		reader, ok := r.Provider.(provider.TrackCommentReader)
		if !ok || !supportsComment(r, "comments.list") {
			return Comments{}, domain.Fail("UNSUPPORTED", "This source does not support track comments")
		}
		if !commentTarget(r, q.ExternalID) {
			return Comments{}, domain.Fail("INVALID_ARGUMENT", "Invalid comment target")
		}
		page, err := reader.TrackComments(ctx, q)
		if err != nil {
			return Comments{}, err
		}
		if online.ValidateComments(r.descriptor.Resources, page, q) != nil {
			return Comments{}, domain.Fail("PROTOCOL_MISMATCH", "Invalid comment page")
		}
		result := Comments{CommentPage: page, hosts: r.descriptor.Resources.ImageHosts}
		if view.VerifiedAt(time.Now()) {
			name := view.DisplayName
			if name == "" {
				name = view.AccountID
			}
			result.Account = &CommentAccount{AccountID: view.AccountID, Revision: view.Revision, DisplayName: name, AvatarURL: view.AvatarURL}
			if _, ok := r.Provider.(provider.TrackCommentWriter); ok && !s.disableCommentPosting {
				result.CanPost = supportsComment(r, "comments.post")
				result.CanReply = supportsComment(r, "comments.reply")
			}
		}
		return result, nil
	})
}

func (s *Service) PostTrackComment(ctx context.Context, owner, id string, post online.CommentPost) (online.CommentReceipt, error) {
	var empty online.CommentReceipt
	if err := post.Validate(); err != nil {
		return empty, err
	}
	if s.disableCommentPosting {
		return empty, domain.Fail("ACCESS_DENIED", "Comment posting is disabled")
	}
	return callWithAccount(ctx, s, owner, id, func(ctx context.Context, r Runtime, view online.AccountView) (online.CommentReceipt, error) {
		writer, ok := r.Provider.(provider.TrackCommentWriter)
		if !ok || !supportsComment(r, "comments.list") || !supportsComment(r, post.Capability()) {
			return empty, domain.Fail("UNSUPPORTED", "This comment action is not supported")
		}
		if !commentTarget(r, post.ExternalID) {
			return empty, domain.Fail("INVALID_ARGUMENT", "Invalid comment target")
		}
		if !view.VerifiedAt(time.Now()) || post.AccountID != view.AccountID || post.AccountRevision != view.Revision {
			return empty, domain.Fail("RESOURCE_CHANGED", "Reload comments to confirm the current account")
		}
		// 断线时平台可能已接收，不能把写操作交给重试队列。
		receipt, err := writer.PostTrackComment(ctx, post)
		if err != nil {
			return empty, err
		}
		if receipt.Validate() != nil {
			return empty, domain.Fail("PROTOCOL_MISMATCH", "Invalid comment receipt")
		}
		return receipt, nil
	})
}
