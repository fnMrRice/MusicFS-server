package storage_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestRefreshTaskPersistenceWorkerContract(t *testing.T) {
	options := storageWorker(t)
	options.DataRoot = t.TempDir()
	ctx := context.Background()
	store, err := storage.Open(ctx, "plugin", options)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	plan := testkit.ScanPlan("music")
	plan.RefreshMetadata = true
	job, _, err := store.Enqueue(ctx, "owner", "local", plan, "refresh-rpc-task")
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ListRefreshTasks(ctx, "owner", "", 200)
	if err != nil || len(page.Items) != 1 || page.ActiveCount != 1 || page.Items[0].ID != job.ID {
		t.Fatal("task page RPC failed", page, err)
	}
	active, err := store.Claim(ctx)
	if err != nil || active.ID != job.ID {
		t.Fatal(active, err)
	}
	task, err := store.CancelRefreshTask(ctx, "owner", job.ID)
	if err != nil || task.Status != "cancelling" {
		t.Fatal("cancel RPC failed", task, err)
	}
	ids, err := store.RefreshTaskMetadataJobs(ctx, "owner", job.ID)
	if err != nil || len(ids) != 0 {
		t.Fatal("metadata task IDs RPC failed", ids, err)
	}
	if err = store.CompleteRefreshTaskCancellation(ctx, "owner", job.ID); err != nil {
		t.Fatal(err)
	}
	task, err = store.GetRefreshTask(ctx, "owner", job.ID)
	if err != nil || task.Status != "cancelled" || !task.CancelRequested {
		t.Fatal("task state RPC failed", task, err)
	}
	if _, err = store.GetRefreshTask(ctx, "other", job.ID); err == nil {
		t.Fatal("RPC exposed another owner's task")
	}

	// 队列协议须保留 JSON 请求、运行状态、空结果和完成后的统计。
	payload := json.RawMessage(`{"mode":"title_artist","expectedRevision":0}`)
	queued, err := store.EnqueueOperation(ctx, "owner", tasks.BulkMerge, "library-operation-rpc", payload)
	if err != nil {
		t.Fatal(err)
	}
	op, err := store.ClaimOperation(ctx)
	if err != nil || op == nil || op.Task.ID != queued.ID || op.Task.OwnerID != "owner" || string(op.Payload) != string(payload) {
		t.Fatal("operation RPC lost the queued request", op, err)
	}
	result, progress := tasks.Result{MergedGroups: 1, MergedSources: 2}, tasks.Progress{Total: 1, Completed: 1}
	if err = store.FinishOperation(ctx, queued.ID, "succeeded", progress, result, nil); err != nil {
		t.Fatal(err)
	}
	completed, err := store.GetRefreshTask(ctx, "owner", queued.ID)
	if err != nil || completed.Status != "succeeded" || completed.Result != result || completed.Progress != progress {
		t.Fatal("operation RPC lost completion", completed, err)
	}
	if next, err := store.ClaimOperation(ctx); err != nil || next != nil {
		t.Fatal("empty operation queue did not return nil", next, err)
	}

	album, err := store.EnqueueOperation(ctx, "owner", tasks.AlbumAutoScrape, "album-pause-rpc", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if op, err := store.ClaimOperation(ctx); err != nil || op == nil || op.Task.ID != album.ID {
		t.Fatal("could not claim album task", op, err)
	}
	albums := []tasks.AlbumRevision{{ID: "first", Revision: 3}, {ID: "second", Revision: 5}}
	if err := store.SaveAlbumPlan(ctx, album.ID, albums); err != nil {
		t.Fatal(err)
	}
	if task, err := store.ControlRefreshTask(ctx, "owner", album.ID, "pause"); err != nil || task.Status != "pausing" {
		t.Fatal("pause RPC failed", task, err)
	}
	checkpoint := tasks.Progress{Total: 2, Completed: 1}
	if _, err := store.CheckpointOperation(ctx, album.ID, checkpoint, tasks.Result{Updated: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if task, err := store.GetRefreshTask(ctx, "owner", album.ID); err != nil || task.Status != "paused" {
		t.Fatal("pause checkpoint was lost", task, err)
	}
	if _, err := store.ControlRefreshTask(ctx, "owner", album.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	if resumed, err := store.ClaimOperation(ctx); err != nil || resumed == nil || resumed.Task.Progress != checkpoint || !slices.Equal(resumed.Albums, albums) {
		t.Fatal("resume RPC lost album plan or progress", resumed, err)
	}
	if _, err := store.ControlRefreshTask(ctx, "owner", completed.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	_, err = store.GetRefreshTask(ctx, "owner", completed.ID)
	matchingError(t, err, "NOT_FOUND")
}
