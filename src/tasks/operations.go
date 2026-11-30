package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

const (
	AlbumAutoScrape = "albumAutoScrape"
	BulkMerge       = "bulkMerge"
)

type AlbumScrapeRequest struct {
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
	Q                  string `json:"q,omitempty"`
}

// AlbumRevision 固定批量刮削开始时的专辑身份与修订。
type AlbumRevision struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

type Operation struct {
	Task    Task
	Payload json.RawMessage
	Albums  []AlbumRevision
}

type OperationRepository interface {
	EnqueueOperation(context.Context, string, string, string, json.RawMessage) (Task, error)
	ClaimOperation(context.Context) (*Operation, error)
	SaveAlbumPlan(context.Context, string, []AlbumRevision) error
	CheckpointOperation(context.Context, string, Progress, Result, *domain.Error) (string, error)
	FinishOperation(context.Context, string, string, Progress, Result, *domain.Error) error
	RecoverOperations(context.Context) error
}

type ReportProgress func(Progress, Result, error) error

var errYield = errors.New("operation yielded at checkpoint")

type ExecuteOperation func(context.Context, Operation, ReportProgress) (Progress, Result, error)

// OperationQueue 串行领取持久化的曲库操作；HTTP 请求结束不影响执行。
type OperationQueue struct {
	repo    OperationRepository
	execute ExecuteOperation
	changed func(string, string)
	wake    chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewOperationQueue(repo OperationRepository, execute ExecuteOperation, changed func(string, string)) *OperationQueue {
	return &OperationQueue{repo: repo, execute: execute, changed: changed, wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (q *OperationQueue) Start(ctx context.Context) error {
	if err := q.repo.RecoverOperations(ctx); err != nil {
		return err
	}
	run, cancel := context.WithCancel(ctx)
	q.cancel = cancel
	go q.work(run)
	return nil
}

func (q *OperationQueue) Close() {
	if q.cancel != nil {
		q.cancel()
		<-q.done
	}
}

func (q *OperationQueue) Enqueue(ctx context.Context, owner, kind, key string, payload json.RawMessage) (Task, error) {
	task, err := q.repo.EnqueueOperation(ctx, owner, kind, key, payload)
	// 提交后请求可能恰好断开，仍唤醒执行器检查队列。
	q.Wake()
	if err == nil {
		q.changed(owner, task.ID)
	}
	return task, err
}

func (q *OperationQueue) Wake() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *OperationQueue) work(ctx context.Context) {
	defer close(q.done)
	for ctx.Err() == nil {
		op, err := q.repo.ClaimOperation(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "Could not claim library task", "error", err)
				waitForRetry(ctx)
			}
			continue
		}
		if op == nil {
			select {
			case <-ctx.Done():
			case <-q.wake:
			}
			continue
		}
		q.changed(op.Task.OwnerID, op.Task.ID)
		q.run(ctx, *op)
	}
}

func (q *OperationQueue) run(ctx context.Context, op Operation) {
	progress, result, err := q.execute(ctx, op, func(p Progress, r Result, firstFailure error) error {
		for ctx.Err() == nil {
			status, err := q.repo.CheckpointOperation(ctx, op.Task.ID, p, r, operationError(firstFailure))
			if err == nil {
				q.changed(op.Task.OwnerID, op.Task.ID)
				if status != "running" {
					return errYield
				}
				return nil
			}
			slog.WarnContext(ctx, "Could not record library task progress", "taskId", op.Task.ID, "error", err)
			waitForRetry(ctx)
		}
		return ctx.Err()
	})
	if errors.Is(err, errYield) {
		return
	}
	status := "succeeded"
	failure := operationError(err)
	if failure != nil {
		status = "failed"
	}
	// 重试保存终态时不再执行业务操作。
	for ctx.Err() == nil {
		if err := q.repo.FinishOperation(ctx, op.Task.ID, status, progress, result, failure); err == nil {
			q.changed(op.Task.OwnerID, op.Task.ID)
			return
		} else {
			slog.WarnContext(ctx, "Could not finish library task", "taskId", op.Task.ID, "error", err)
		}
		waitForRetry(ctx)
	}
}

func operationError(err error) *domain.Error {
	if err == nil {
		return nil
	}
	var failure *domain.Error
	if errors.As(err, &failure) {
		return failure
	}
	return &domain.Error{Code: "TEMPORARY_FAILURE", Message: "Could not complete the library task"}
}

func waitForRetry(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
