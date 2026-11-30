package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

func (s *Store) ControlRefreshTask(ctx context.Context, owner, id, action string) (tasks.Task, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return tasks.Task{}, err
	}
	defer tx.Rollback()
	var task tasks.Task
	if strings.HasPrefix(id, operationPrefix) {
		task, err = controlOperation(ctx, tx, owner, id, action)
	} else {
		task, err = controlRefreshTask(ctx, tx, owner, id, action)
	}
	if err != nil {
		return tasks.Task{}, err
	}
	return task, tx.Commit()
}

func controlOperation(ctx context.Context, tx *sql.Tx, owner, id, action string) (tasks.Task, error) {
	// 先锁定所属记录，令领取、检查点和并发控制按数据库顺序生效。
	if _, err := tx.ExecContext(ctx, "UPDATE library_operations SET queue_control=queue_control WHERE id=? AND (?='' OR owner=?) AND queue_control!='deleted'", id, owner, owner); err != nil {
		return tasks.Task{}, err
	}
	op, err := getOperation(ctx, tx, owner, id)
	if err != nil {
		return tasks.Task{}, err
	}
	task := op.Task
	var control string
	switch action {
	case "pause":
		if task.Status == "paused" || task.Status == "pausing" {
			return task, nil
		}
		if !task.Pausable {
			return task, domain.Fail("CONFLICT", "Task cannot be paused in its current state")
		}
		control = "pause"
	case "resume":
		if task.Status == "queued" || task.Status == "running" {
			return task, nil
		}
		if task.Status != "paused" {
			return task, domain.Fail("CONFLICT", "Task is not paused")
		}
	case "delete":
		switch task.Status {
		case "succeeded", "failed", "cancelled":
		default:
			return task, domain.Fail("CONFLICT", "Only finished tasks can be deleted")
		}
		control = "deleted"
	default:
		return task, domain.Fail("INVALID_ARGUMENT", "Unknown task action")
	}
	_, err = tx.ExecContext(ctx, "UPDATE library_operations SET queue_control=?,updated_at=? WHERE id=?", control, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil || action == "delete" {
		return task, err
	}
	op, err = getOperation(ctx, tx, owner, id)
	return op.Task, err
}

// CheckpointOperation 同一事务落盘单张专辑的结果，并将暂停或取消意图应用于下一个工作项。
func (s *Store) CheckpointOperation(ctx context.Context, id string, p tasks.Progress, r tasks.Result, failure *domain.Error) (string, error) {
	progress, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	result, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	detail, err := json.Marshal(failure)
	if err != nil {
		return "", err
	}
	var state string
	err = s.DB.QueryRowContext(ctx, `UPDATE library_operations SET
 state=CASE queue_control WHEN 'pause' THEN 'queued' WHEN 'cancel' THEN 'cancelled' ELSE state END,
 progress=?, result=?, failure=CASE WHEN queue_control='cancel' THEN NULL ELSE ? END,
 album_plan=CASE WHEN queue_control='cancel' THEN NULL ELSE album_plan END,
 queue_control=CASE WHEN queue_control='cancel' THEN '' ELSE queue_control END, updated_at=?
 WHERE id=? AND state='running' RETURNING state`, string(progress), string(result), string(detail), time.Now().UTC().Format(time.RFC3339Nano), id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		// 上次检查点通信中断时，暂停或取消可能已持久化。
		err = s.DB.QueryRowContext(ctx, "SELECT state FROM library_operations WHERE id=?", id).Scan(&state)
	}
	return state, err
}
