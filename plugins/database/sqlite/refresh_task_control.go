package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

// 暂停时允许已经领取的扫描或单首元数据处理完成，阻止领取下一项。
const refreshInFlightSQL = `j.state='running' OR (j.state='succeeded' AND EXISTS (
 SELECT 1 FROM metadata_automation a WHERE a.scan_job_id=j.id AND a.owner=j.owner
 AND a.scan_generation=j.generation AND a.plan_digest=j.plan_digest AND a.reason='refreshMetadata'
 AND a.state IN ('preparing','running')))`

func controlRefreshTask(ctx context.Context, tx *sql.Tx, owner, id, action string) (tasks.Task, error) {
	j, err := refreshJob(ctx, tx, owner, id)
	if err != nil {
		return tasks.Task{}, err
	}
	task, err := refreshTask(ctx, tx, j)
	if err != nil {
		return task, err
	}
	var control string
	switch action {
	case "pause":
		if task.Status == "pausing" || task.Status == "paused" {
			return task, nil
		}
		if !task.Pausable {
			return task, domain.Fail("CONFLICT", "Refresh task cannot be paused")
		}
		control = "pause"
	case "resume":
		if task.Status == "queued" || task.Status == "running" {
			return task, nil
		}
		if task.Status != "paused" {
			return task, domain.Fail("CONFLICT", "Refresh task is not paused")
		}
	case "delete":
		if task.Status != "succeeded" && task.Status != "failed" && task.Status != "cancelled" {
			return task, domain.Fail("CONFLICT", "Only finished tasks can be deleted")
		}
		// 保留扫描记录、幂等收据和已发布内容，仅移除任务队列中的记录。
		_, err = tx.ExecContext(ctx, "UPDATE jobs SET queue_control='deleted' WHERE id=?", id)
		return task, err
	default:
		return task, domain.Fail("INVALID_ARGUMENT", "Unknown task action")
	}
	j.UpdatedAt = time.Now().UTC()
	_, err = tx.ExecContext(ctx, "UPDATE jobs SET queue_control=?,updated_at=? WHERE id=?", control, j.UpdatedAt.Format(time.RFC3339Nano), id)
	if err != nil {
		return task, err
	}
	return refreshTask(ctx, tx, j)
}
