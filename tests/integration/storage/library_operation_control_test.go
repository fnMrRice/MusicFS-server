package storage_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

func TestLibraryOperationRecoveryHonorsPauseAndCancellation(t *testing.T) {
	store := evidenceStore(t)
	ctx := t.Context()
	album := enqueueLibraryOperation(t, store, "admin", tasks.AlbumAutoScrape, "recover-paused", "{}")
	merge := enqueueLibraryOperation(t, store, "admin", tasks.BulkMerge, "recover-waiting", "{}")
	service := tasks.New(store, nil, nil, nil)
	defer service.Close()
	if task, err := service.Pause(ctx, "admin", merge.ID); err != nil || task.Status != "paused" {
		t.Fatal(task, err)
	}
	op, err := store.ClaimOperation(ctx)
	if err != nil || op == nil || op.Task.ID != album.ID {
		t.Fatal(op, err)
	}
	plan := []tasks.AlbumRevision{{ID: "original", Revision: 7}}
	if err := store.SaveAlbumPlan(ctx, album.ID, plan); err != nil {
		t.Fatal(err)
	}
	if task, err := service.Pause(ctx, "admin", album.ID); err != nil || task.Status != "pausing" {
		t.Fatal(task, err)
	}
	if err := store.RecoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	if op, err := store.ClaimOperation(ctx); err != nil || op != nil {
		t.Fatal("recovery started paused work", op, err)
	}
	if task, err := service.Resume(ctx, "admin", album.ID); err != nil || task.Status != "queued" {
		t.Fatal(task, err)
	}
	op, err = store.ClaimOperation(ctx)
	if err != nil || op == nil || !slices.Equal(op.Albums, plan) {
		t.Fatal("recovery lost album plan", op, err)
	}
	if task, err := service.Cancel(ctx, "admin", album.ID); err != nil || task.Status != "cancelling" {
		t.Fatal(task, err)
	}
	if err := store.RecoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	if task, err := service.Get(ctx, "admin", album.ID); err != nil || task.Status != "cancelled" {
		t.Fatal(task, err)
	}
	if task, err := service.Cancel(ctx, "admin", merge.ID); err != nil || task.Status != "cancelled" {
		t.Fatal(task, err)
	}
	if op, err := store.ClaimOperation(ctx); err != nil || op != nil {
		t.Fatal(op, err)
	}
}

func TestAlbumTaskControlReleasesWorkerAndResumesAtCheckpoint(t *testing.T) {
	store := evidenceStore(t)
	ctx := t.Context()
	album := enqueueLibraryOperation(t, store, "admin", tasks.AlbumAutoScrape, "checkpoint-album", "{}")
	other := enqueueLibraryOperation(t, store, "admin", tasks.BulkMerge, "checkpoint-merge", "{}")
	service := tasks.New(store, nil, nil, nil)
	defer service.Close()
	// 在执行器领取后控制当前项目的结束时机，验证暂停不会丢失该项目的结果。
	claimed := make(chan tasks.Operation, 3)
	proceed := make(chan struct{})
	changed := make(chan struct{}, 16)
	plan := []tasks.AlbumRevision{{ID: "first", Revision: 2}, {ID: "second", Revision: 1}}
	current := tasks.Progress{Total: 2, Completed: 1}
	partial := tasks.Result{Failed: 1}
	firstFailure := &domain.Error{Code: "SOURCE_OFFLINE", Message: "Album catalog unavailable"}
	queue := tasks.NewOperationQueue(store, func(ctx context.Context, op tasks.Operation, report tasks.ReportProgress) (tasks.Progress, tasks.Result, error) {
		claimed <- op
		if op.Task.ID == other.ID {
			return tasks.Progress{Total: 1, Completed: 1}, tasks.Result{}, nil
		}
		if op.Albums == nil {
			if err := store.SaveAlbumPlan(ctx, op.Task.ID, plan); err != nil {
				return tasks.Progress{}, tasks.Result{}, err
			}
		}
		select {
		case <-ctx.Done():
			return current, partial, ctx.Err()
		case <-proceed:
		}
		if op.Albums == nil {
			return current, partial, report(current, partial, firstFailure)
		}
		final := tasks.Progress{Total: 2, Completed: 2}
		result := tasks.Result{Failed: 1, Updated: 1}
		return final, result, report(final, result, op.Task.Error)
	}, func(string, string) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	if err := queue.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	service.OnResumed = queue.Wake
	claim := func() tasks.Operation {
		t.Helper()
		select {
		case op := <-claimed:
			return op
		case <-time.After(5 * time.Second):
			t.Fatal("task was not claimed")
			return tasks.Operation{}
		}
	}
	waitFor := func(id, status string) tasks.Task {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			task, err := service.Get(ctx, "admin", id)
			if err != nil {
				t.Fatal(err)
			}
			if task.Status == status {
				return task
			}
			select {
			case <-changed:
			case <-deadline:
				t.Fatalf("task %s has status %s, want %s", id, task.Status, status)
			}
		}
	}
	if op := claim(); op.Task.ID != album.ID {
		t.Fatal(op)
	}
	for range 2 {
		task, err := service.Pause(ctx, "admin", album.ID)
		if err != nil || task.Status != "pausing" || task.Pausable {
			t.Fatal(task, err)
		}
	}
	matchingError(t, service.Delete(ctx, "admin", album.ID), "CONFLICT")
	proceed <- struct{}{}
	if op := claim(); op.Task.ID != other.ID {
		t.Fatal("paused task blocked the next operation", op)
	}
	waitFor(other.ID, "succeeded")
	paused := waitFor(album.ID, "paused")
	if paused.Progress != current || paused.Result != partial || paused.Error == nil || paused.Error.Code != firstFailure.Code {
		t.Fatal(paused)
	}
	page, err := service.List(ctx, "admin", "", 1)
	if err != nil || page.ActiveCount != 0 || page.NextCursor == nil || *page.NextCursor != other.ID {
		t.Fatal(page, err)
	}
	if err = service.Delete(ctx, "admin", other.ID); err != nil {
		t.Fatal(err)
	}
	page, err = service.List(ctx, "admin", *page.NextCursor, 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != album.ID {
		t.Fatal("deleted cursor lost the next page", page, err)
	}
	if _, err = service.Resume(ctx, "admin", album.ID); err != nil {
		t.Fatal(err)
	}
	op := claim()
	if op.Task.ID != album.ID || op.Task.Progress != current || !slices.Equal(op.Albums, plan) {
		t.Fatal("resume lost the original selection or checkpoint", op)
	}
	if task, err := service.Cancel(ctx, "admin", album.ID); err != nil || task.Status != "cancelling" {
		t.Fatal(task, err)
	}
	proceed <- struct{}{}
	done := waitFor(album.ID, "cancelled")
	if done.Progress.Completed != 2 || done.Result.Updated != 1 {
		t.Fatal("cancellation lost the last completed item", done)
	}
	if err := service.Delete(ctx, "admin", album.ID); err != nil {
		t.Fatal(err)
	}
	_, err = service.Get(ctx, "admin", album.ID)
	matchingError(t, err, "NOT_FOUND")
	page, err = service.List(ctx, "admin", "", 10)
	if err != nil || len(page.Items) != 0 || page.ActiveCount != 0 {
		t.Fatal(page, err)
	}
}
