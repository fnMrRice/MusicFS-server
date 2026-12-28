package jobs

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

type Service struct {
	// OnChanged 在启动调度前设置，任务状态提交后通知当前用户。
	OnChanged func(owner, jobID string, refreshMetadata bool)

	repo     Repository
	handlers map[string]Handler
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	wake     chan struct{}
	failure  error
	running  map[string]execution
}

func New(repo Repository) *Service {
	return &Service{repo: repo, handlers: map[string]Handler{}, running: map[string]execution{}, wake: make(chan struct{}, 1)}
}
func (s *Service) Register(kind string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[kind] = h
}
func (s *Service) Err() error { s.mu.Lock(); defer s.mu.Unlock(); return s.failure }
func (s *Service) Submit(ctx context.Context, user, target string, plan pluginproto.ScanPlan, key string) (Job, bool, error) {
	if err := s.Err(); err != nil {
		return Job{}, false, err
	}
	job, merged, err := s.repo.Enqueue(ctx, user, target, plan, key)
	if err == nil {
		slog.InfoContext(ctx, "Scan task queued", "jobId", job.ID, "instanceId", target, "merged", merged, "roots", len(plan.Roots))
		if !merged {
			s.changed(job)
			// 通知只负责唤醒，领取顺序和执行权由存储决定。
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
	}
	return job, merged, err
}
func (s *Service) Get(ctx context.Context, user, id string) (Job, error) {
	j, err := s.repo.GetJob(ctx, user, id)
	if err == nil && !IsTerminal(j.Status) {
		if stopped := s.Err(); stopped != nil {
			return Job{}, stopped
		}
	}
	return j, err
}
func (s *Service) UpdateProgress(ctx context.Context, job Job, observed int) error {
	err := s.repo.UpdateProgress(ctx, job, observed)
	if err == nil {
		s.changed(job)
	}
	return err
}
func (s *Service) changed(job Job) {
	if s.OnChanged != nil {
		s.OnChanged(job.Owner, job.ID, job.Plan.RefreshMetadata)
	}
}
func (s *Service) ScanStatus(ctx context.Context, user, provider string) (ScanStatus, error) {
	status, err := s.repo.ScanStatus(ctx, user, provider)
	if err == nil && status.Job != nil && !IsTerminal(status.Job.Status) {
		if stopped := s.Err(); stopped != nil {
			return ScanStatus{}, stopped
		}
	}
	return status, err
}
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil {
		return domain.Fail("CONFLICT", "Scan scheduler is already started")
	}
	if err := s.repo.RecoverJobs(ctx); err != nil {
		return err
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	slog.DebugContext(ctx, "Scan scheduler started")
	go s.run(ctx)
	return nil
}
func (s *Service) run(ctx context.Context) {
	defer close(s.done)
	const idlePoll = 100 * time.Millisecond
	timer := time.NewTimer(idlePoll)
	defer timer.Stop()
	for ctx.Err() == nil {
		// 领取前合并已有通知，保留查询期间到达的通知，避免错过新任务。
		select {
		case <-s.wake:
		default:
		}
		job, err := s.repo.Claim(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			// 空闲时仍需发现到期的重试任务和从暂停恢复的任务。
			timer.Reset(idlePoll)
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			case <-timer.C:
			}
			continue
		}
		if err != nil {
			if ctx.Err() == nil {
				s.stopFailed()
			}
			return
		}
		s.changed(job)
		s.mu.Lock()
		h := s.handlers[job.Kind]
		s.mu.Unlock()
		started := time.Now()
		slog.InfoContext(ctx, "Scan task started", "jobId", job.ID, "instanceId", job.ProviderInstanceID, "attempt", job.AttemptCount)
		var n int
		if h == nil {
			err = domain.Fail("UNSUPPORTED", "Unsupported scan task type")
		} else {
			n, err = s.execute(ctx, job, h)
		}
		if !s.finish(job, n, err) {
			s.stopFailed()
			return
		}
		s.changed(job)
		s.logFinished(job, time.Since(started))
	}
}

// 关停后仍为任务收尾单独预留落盘时间。落盘失败时停止领取，
// 重启后恢复原执行记录，保留已消耗的尝试次数。
func (s *Service) finish(job Job, n int, failure error) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		err := s.repo.Finish(ctx, job, n, failure)
		if err == nil {
			return true
		}
		// 提交结果不明确时，回读确认本次执行已结束或被取代。
		// 单凭冲突无法判断，直接退出可能让任务停留在运行中。
		if current, e := s.repo.GetJob(ctx, job.Owner, job.ID); e == nil && (current.Generation != job.Generation || current.Status != "running") {
			return true
		}
		if attempt == 2 {
			break
		}
		slog.DebugContext(ctx, "Scan task state persistence retry", "jobId", job.ID, "attempt", attempt+1, "errorCode", "TEMPORARY_FAILURE")
		timer := time.NewTimer(time.Duration(attempt+1) * 100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	return false
}
func (s *Service) stopFailed() {
	s.mu.Lock()
	s.failure = domain.Fail("TEMPORARY_FAILURE", "Scan scheduler stopped because durable task state is unavailable; restart after resolving storage failure")
	s.mu.Unlock()
	slog.Error("Scan scheduler stopped because durable task state is unavailable")
}
func (s *Service) Close() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}
