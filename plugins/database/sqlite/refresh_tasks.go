package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

func refreshJob(ctx context.Context, tx *sql.Tx, owner, id string) (jobs.Job, error) {
	j, err := readJob(tx.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id=? AND (?='' OR owner=?) AND queue_control<>'deleted' AND json_extract(plan,'$.refreshMetadata')=1", id, owner, owner))
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.Fail("NOT_FOUND", "Refresh task not found")
	}
	return j, err
}

func refreshTask(ctx context.Context, tx *sql.Tx, j jobs.Job) (tasks.Task, error) {
	task := tasks.Task{ID: j.ID, Kind: "metadataRefresh", OwnerID: j.Owner, ProviderInstanceID: j.ProviderInstanceID, RootIDs: j.RootIDs, Roots: []tasks.Root{}, Status: "queued", Phase: "queued", Cancellable: true, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, Error: j.Error}
	task.Progress.Observed = j.Progress.Observed
	if err := refreshTaskSummary(ctx, tx, j, &task); err != nil {
		return task, err
	}
	switch j.Status {
	case "running":
		task.Status, task.Phase = "running", "scanning"
	case "succeeded":
		task.Status, task.Phase = "running", "metadata"
		if task.Progress.MetadataCompleted == task.Progress.MetadataTotal {
			task.Status, task.Phase, task.Cancellable = "succeeded", "finished", false
			if task.Result.Failed > 0 || task.Error != nil {
				task.Status = "failed"
			}
		}
	case "failed", "paused":
		task.Status, task.Phase, task.Cancellable = "failed", "finished", false
	case "cancelled":
		task.Status, task.Phase, task.Cancellable = "cancelled", "finished", false
	}
	var requested, completed sql.NullString
	var paused, draining bool
	err := tx.QueryRowContext(ctx, `SELECT j.queue_control='pause', j.queue_control='pause' AND (`+refreshInFlightSQL+`), c.requested_at,c.completed_at
 FROM jobs j LEFT JOIN refresh_task_cancellations c ON c.job_id=j.id WHERE j.id=?`, j.ID).Scan(&paused, &draining, &requested, &completed)
	if err != nil {
		return task, err
	}
	if requested.Valid {
		task.CancelRequested, task.Cancellable, task.Status, task.Phase = true, false, "cancelling", "finished"
		stamp := requested.String
		if completed.Valid {
			task.Status, stamp = "cancelled", completed.String
		}
		if updated, e := time.Parse(time.RFC3339Nano, stamp); e == nil && updated.After(task.UpdatedAt) {
			task.UpdatedAt = updated
		}
		task.Error = &domain.Error{Code: "CANCELED", Message: "Refresh task cancelled"}
	} else if task.Cancellable {
		task.Pausable = !paused
		if paused {
			task.Status = "paused"
			if draining {
				task.Status = "pausing"
			}
		}
	}
	return task, nil
}

func (s *Store) GetRefreshTask(ctx context.Context, owner, id string) (tasks.Task, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return tasks.Task{}, err
	}
	defer tx.Rollback()
	return readLibraryTask(ctx, tx, owner, id)
}

func readLibraryTask(ctx context.Context, tx *sql.Tx, owner, id string) (tasks.Task, error) {
	if strings.HasPrefix(id, operationPrefix) {
		op, err := getOperation(ctx, tx, owner, id)
		return op.Task, err
	}
	j, err := refreshJob(ctx, tx, owner, id)
	if err != nil {
		return tasks.Task{}, err
	}
	return refreshTask(ctx, tx, j)
}

func (s *Store) ListRefreshTasks(ctx context.Context, owner, cursor string, limit int) (tasks.Page, error) {
	page := tasks.Page{Items: []tasks.Task{}}
	if limit < 1 || limit > 200 {
		return page, domain.Fail("INVALID_ARGUMENT", "Invalid task page size")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var cursorTime string
	if cursor != "" {
		err := tx.QueryRowContext(ctx, `SELECT created_at FROM jobs WHERE id=? AND (?='' OR owner=?) AND json_extract(plan,'$.refreshMetadata')=1
 UNION ALL SELECT created_at FROM library_operations WHERE id=? AND (?='' OR owner=?)`, cursor, owner, owner, cursor, owner, owner).Scan(&cursorTime)
		if errors.Is(err, sql.ErrNoRows) {
			return page, domain.Fail("INVALID_ARGUMENT", "Invalid task cursor")
		}
		if err != nil {
			return page, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM (
 SELECT id,owner,created_at FROM jobs WHERE queue_control!='deleted' AND json_extract(plan,'$.refreshMetadata')=1
 UNION ALL SELECT id,owner,created_at FROM library_operations WHERE queue_control!='deleted'
 ) AS all_tasks WHERE (?='' OR owner=?) AND (?='' OR rtrim(created_at,'Z')<rtrim(?,'Z') OR (created_at=? AND id<?))
 ORDER BY rtrim(created_at,'Z') DESC,id DESC LIMIT ?`, owner, owner, cursor, cursorTime, cursorTime, cursor, limit+1)
	if err != nil {
		return page, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return page, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(ids) > limit {
		id := ids[limit-1]
		page.NextCursor = &id
		ids = ids[:limit]
	}
	for _, id := range ids {
		task, err := readLibraryTask(ctx, tx, owner, id)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, task)
	}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM library_operations WHERE (?='' OR owner=?) AND (state='running' OR (state='queued' AND queue_control=''))) + COUNT(*) FROM jobs j LEFT JOIN refresh_task_cancellations c ON c.job_id=j.id
 WHERE json_extract(j.plan,'$.refreshMetadata')=1 AND (?='' OR j.owner=?) AND (j.queue_control='' OR (j.queue_control='pause' AND (`+refreshInFlightSQL+`))) AND
 ((c.job_id IS NOT NULL AND c.completed_at IS NULL) OR (c.job_id IS NULL AND
 (j.state IN ('queued','retry_wait','running') OR (j.state='succeeded' AND EXISTS(SELECT 1 FROM metadata_automation a WHERE a.scan_job_id=j.id AND a.owner=j.owner AND a.scan_generation=j.generation AND a.plan_digest=j.plan_digest AND a.reason='refreshMetadata' AND a.state IN ('queued','preparing','running'))))))`, owner, owner, owner, owner).Scan(&page.ActiveCount)
	return page, err
}

var _ tasks.Repository = (*Store)(nil)
