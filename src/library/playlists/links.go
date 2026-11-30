package playlists

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

type PlaylistLink struct {
	RemoteRef
	Platform         string `json:"platform"`
	PlaylistID       string `json:"playlistId"`
	RemotePlaylistID string `json:"remotePlaylistId,omitempty"`
	JobID            string `json:"jobId,omitempty"`
	PendingCount     int    `json:"pendingCount"`
	LastErrorCode    string `json:"lastErrorCode,omitempty"`
}

type LinkAddition struct {
	ID    int64
	Owner string
	RemoteRef
	TrackID   string
	Attempts  int
	Match     *ComposerMatch
	AddedFrom *AddedFrom
}

// ComposerMatch 保存歌名及专辑已匹配、作曲仍需向平台确认的曲目编号。
type ComposerMatch struct {
	Composers []string `json:"composers"`
	TrackIDs  []string `json:"trackIds"`
}

type LinkRepository interface {
	PlaylistLinks(context.Context, string) ([]PlaylistLink, error)
	LinkPlaylist(context.Context, string, Binding, string) (PlaylistLink, error)
	UnlinkPlaylist(context.Context, string, RemoteRef, string) error
	NextPlaylistAddition(context.Context) (*LinkAddition, error)
	ConfirmPlaylistAddition(context.Context, int64, string, int64) error
	PlaylistAddedFrom(context.Context, string, RemoteRef, map[string]int64) (map[string]AddedFrom, error)
	ResolvePlaylistAddition(context.Context, int64, string) error
	FinishPlaylistAddition(context.Context, int64, string, int64) error
}

type PlaylistWriter interface {
	AuthorizePlaylistWrite(context.Context, string, RemoteRef) (Binding, error)
	AddPlaylistTrack(context.Context, string, RemoteRef, string, bool) (int64, error)
	PlaylistTrackComposers(context.Context, string, RemoteRef, string) ([]string, error)
}

type LinkService struct {
	repo   LinkRepository
	writer PlaylistWriter
	mu     sync.Mutex
	active *LinkAddition
	cancel context.CancelFunc
	done   chan struct{}
}

func NewLinks(repo LinkRepository, writer PlaylistWriter) *LinkService {
	return &LinkService{repo: repo, writer: writer}
}

func (s *LinkService) List(ctx context.Context, owner string) ([]PlaylistLink, error) {
	return s.repo.PlaylistLinks(ctx, owner)
}

func (s *LinkService) Link(ctx context.Context, owner string, ref RemoteRef, playlistID string) (PlaylistLink, error) {
	if ref.Validate() != nil || ref.AccountID == "" || !ValidID(playlistID) {
		return PlaylistLink{}, Invalid()
	}
	binding, err := s.writer.AuthorizePlaylistWrite(ctx, owner, ref)
	if err != nil {
		return PlaylistLink{}, err
	}
	if binding.RemoteRef != ref {
		return PlaylistLink{}, domain.Fail("ACCESS_DENIED", "Playlist write authorization does not match the requested platform account")
	}
	return s.repo.LinkPlaylist(ctx, owner, binding, playlistID)
}

func (s *LinkService) Unlink(ctx context.Context, owner string, ref RemoteRef, playlistID string) error {
	if ref.Validate() != nil || ref.AccountID == "" || !ValidID(playlistID) {
		return Invalid()
	}
	// 领取任务和解除关联共用短锁；只有目标相同的在途请求需要取消并等待结束。
	s.mu.Lock()
	err := s.repo.UnlinkPlaylist(ctx, owner, ref, playlistID)
	var done chan struct{}
	if err == nil && s.active != nil && s.active.Owner == owner && s.active.RemoteRef == ref {
		s.cancel()
		done = s.done
	}
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (s *LinkService) Start(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() { defer close(done); s.run(ctx) }()
	return func() { cancel(); <-done }
}

const playlistWriteTimeout = 20 * time.Second

func (s *LinkService) deliver(ctx context.Context, addition *LinkAddition) (int64, error) {
	if addition.Match != nil {
		matched, err := s.matchComposer(ctx, addition)
		if err != nil {
			return 0, err
		}
		if matched == "" {
			return 0, s.repo.FinishPlaylistAddition(ctx, addition.ID, "", 0)
		}
		// 先固化目标曲目；写入后的重试继续使用同一个编号。
		return 0, s.repo.ResolvePlaylistAddition(ctx, addition.ID, matched)
	}
	write, cancel := context.WithTimeout(ctx, playlistWriteTimeout)
	defer cancel()
	return s.writer.AddPlaylistTrack(write, addition.Owner, addition.RemoteRef, addition.TrackID, addition.AddedFrom != nil)
}

func (s *LinkService) matchComposer(ctx context.Context, addition *LinkAddition) (string, error) {
	wanted := audiotypes.TrackCreditNames(addition.Match.Composers)
	var retry error
	for _, id := range addition.Match.TrackIDs {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		lookup, cancel := context.WithTimeout(ctx, playlistWriteTimeout)
		credits, err := s.writer.PlaylistTrackComposers(lookup, addition.Owner, addition.RemoteRef, id)
		cancel()
		if err != nil {
			// 曲目已下架或来源不提供作曲资料时跳过；暂时失败仍给后续候选一次命中机会。
			if code := FailureCode(err); code != "NOT_FOUND" && code != "UNSUPPORTED" {
				retry = err
			}
			continue
		}
		for name := range audiotypes.TrackCreditNames(credits) {
			if wanted[name] {
				return id, nil
			}
		}
	}
	return "", retry
}

// 单工作协程按入队顺序处理到期任务。中断后保留记录，重复投递由平台添加操作去重。
func (s *LinkService) run(ctx context.Context) {
	for ctx.Err() == nil {
		s.mu.Lock()
		next, err := s.repo.NextPlaylistAddition(ctx)
		var send context.Context
		if err == nil && next != nil {
			send, s.cancel = context.WithCancel(ctx)
			s.active, s.done = next, make(chan struct{})
		}
		s.mu.Unlock()
		if send != nil {
			var addedAtMS int64
			addedAtMS, err = s.deliver(send, next)
			s.mu.Lock()
			s.cancel()
			close(s.done)
			s.active = nil
			s.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			// 核实已消费当前记录，或把它原地转换成了下一次要发送的追加。
			if err == nil && next.Match != nil {
				continue
			}
			code := ""
			var retryAt int64
			if err != nil {
				code = FailureCode(err)
				delay := min(time.Hour, 5*time.Second<<min(10, next.Attempts))
				retryAt = time.Now().Add(delay).Unix()
				slog.WarnContext(ctx, "Playlist track sync deferred", "additionId", next.ID, "errorCode", code)
			}
			if err == nil && addedAtMS > 0 {
				err = s.repo.ConfirmPlaylistAddition(ctx, next.ID, next.TrackID, addedAtMS)
			} else {
				err = s.repo.FinishPlaylistAddition(ctx, next.ID, code, retryAt)
			}
			if err == nil {
				continue
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Playlist sync queue unavailable", "errorCode", FailureCode(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
