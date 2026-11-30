package storage_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/metadata/enrichment"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPausedRefreshReleasesQueueAndCanBeCancelledAndDeleted(t *testing.T) {
	ctx, s := t.Context(), evidenceStore(t)
	job := queuedRefreshTask(t, s, "admin", "local")
	task, err := s.ControlRefreshTask(ctx, "admin", job.ID, "pause")
	if err != nil || task.Status != "paused" || task.Pausable || !task.Cancellable {
		t.Fatal(task, err)
	}
	_, err = s.ControlRefreshTask(ctx, "admin", job.ID, "delete")
	matchingError(t, err, "CONFLICT")
	_, err = s.ControlRefreshTask(ctx, "other", job.ID, "resume")
	matchingError(t, err, "NOT_FOUND")
	other := queuedRefreshTask(t, s, "admin", "other")
	if claimed, err := s.Claim(ctx); err != nil || claimed.ID != other.ID {
		t.Fatal(claimed, err)
	}
	task, err = s.CancelRefreshTask(ctx, "admin", job.ID)
	if err != nil || task.Status != "cancelled" {
		t.Fatal(task, err)
	}
	if _, err = s.ControlRefreshTask(ctx, "admin", job.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	_, err = s.GetRefreshTask(ctx, "admin", job.ID)
	matchingError(t, err, "NOT_FOUND")
	if page, err := s.ListRefreshTasks(ctx, "admin", "", 50); err != nil || len(page.Items) != 1 || page.ActiveCount != 1 {
		t.Fatal(page, err)
	}
	if scan, err := s.GetJob(ctx, "admin", job.ID); err != nil || scan.Status != "cancelled" {
		t.Fatal("scan history lost", scan, err)
	}
}

func TestRefreshPauseDrainsCurrentWorkBeforeHoldingNextTrack(t *testing.T) {
	ctx, s := t.Context(), evidenceStore(t)
	job := runningRefreshTask(t, s)
	check := func(status string, active int) {
		t.Helper()
		page, err := s.ListRefreshTasks(ctx, "admin", "", 50)
		if err != nil || page.ActiveCount != active || len(page.Items) != 1 || page.Items[0].Status != status {
			t.Fatal(status, page, err)
		}
	}
	control := func(action string) {
		t.Helper()
		if _, err := s.ControlRefreshTask(ctx, "admin", job.ID, action); err != nil {
			t.Fatal(action, err)
		}
	}
	control("pause")
	check("pausing", 1)
	items := []library.Observation{evidenceObservation("one", "v1"), evidenceObservation("two", "v1")}
	for i := range items {
		items[i].RootID = "music"
	}
	if err := s.Publish(ctx, job, testkit.ScanPublication(job, items)); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, job, len(items), nil); err != nil {
		t.Fatal(err)
	}
	check("paused", 0)
	if _, err := s.NextAutomation(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("claimed a paused item", err)
	}
	control("resume")
	work, err := s.NextAutomation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	policy := enrichment.AutomaticPolicy{Enabled: true, InstancePriority: []string{"scraper"}, Fields: []string{"lyrics"}}
	control("pause")
	if err := s.PrepareAutomation(ctx, work.TriggerID, policy); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("claimed a previously selected item after pause", err)
	}
	control("resume")
	if err := s.PrepareAutomation(ctx, work.TriggerID, policy); err != nil {
		t.Fatal(err)
	}
	control("pause")
	check("pausing", 1)
	if err := s.FinishAutomation(ctx, work.TriggerID, "completed", nil); err != nil {
		t.Fatal(err)
	}
	check("paused", 0)
	control("resume")
	remaining, err := s.NextAutomation(ctx)
	if err != nil || remaining.TriggerID == work.TriggerID {
		t.Fatal("resume did not select remaining work", remaining, err)
	}
}
