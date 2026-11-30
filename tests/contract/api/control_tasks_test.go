package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

type observedQueue struct {
	taskHTTPService
	reads          atomic.Int32
	oldJobFinished atomic.Bool
	oldJobDeleted  atomic.Bool
}

func (s *observedQueue) List(ctx context.Context, owner, cursor string, limit int) (tasks.Page, error) {
	s.reads.Add(1)
	page, err := s.taskHTTPService.List(ctx, owner, cursor, limit)
	if s.oldJobDeleted.Load() {
		page.Items = slices.DeleteFunc(page.Items, func(task tasks.Task) bool { return task.ID == "job-50" })
	}
	if s.oldJobFinished.Load() {
		page.ActiveCount--
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.NextCursor = &page.Items[limit-1].ID
	}
	return page, err
}

func (s *observedQueue) Get(ctx context.Context, owner, id string) (tasks.Task, error) {
	if id == "job-50" && s.oldJobDeleted.Load() {
		return tasks.Task{}, domain.Fail("NOT_FOUND", "Task not found")
	}
	task, err := s.taskHTTPService.Get(ctx, owner, id)
	if err == nil && id == "job-50" && s.oldJobFinished.Load() {
		task.Status, task.Phase = "succeeded", "finished"
	}
	return task, err
}

func TestControlTaskSubscriptionPushesPageCountAndHistoricalChanges(t *testing.T) {
	s := api.New(api.Options{SecureCookie: true, Auth: auth.New(testToken, []string{origin})})
	queue := &observedQueue{}
	for i := range 51 {
		queue.items = append(queue.items, tasks.Task{ID: fmt.Sprintf("job-%d", i), OwnerID: "admin"})
	}
	queue.items = append(queue.items, tasks.Task{ID: "other-job", OwnerID: "other"})
	s.RegisterTasks(queue)
	host := controlHTTP(t, s, nil)
	listener := connectControl(t, host, s)
	admin := connectControl(t, host, s)
	subscribe := func(conn *websocket.Conn, id string, want int) {
		t.Helper()
		response := controlCall(t, conn, id, "POST", "/tasks/subscription", map[string]string{"subscriptionId": id}, "")
		if response.Status != want {
			t.Fatalf("subscribe %s returned %d", id, response.Status)
		}
	}
	check := func(conn *websocket.Conn, id string, reset bool, count int, history ...string) {
		t.Helper()
		var snap struct {
			SubscriptionID string
			Page           tasks.Page
			Changed        []tasks.Task
			Reset          bool
		}
		for {
			event := readControl(t, conn, "event")
			if event.Event == "tasks.snapshot" {
				if err := json.Unmarshal(event.Data, &snap); err != nil {
					t.Fatal(err)
				}
				break
			}
		}
		if snap.SubscriptionID != id || snap.Reset != reset || snap.Page.ActiveCount != count || len(snap.Page.Items) != min(count, 50) || len(snap.Changed) != len(history) {
			t.Fatalf("unexpected snapshot for %s: reset=%t count=%d rows=%d changes=%v", snap.SubscriptionID, snap.Reset, snap.Page.ActiveCount, len(snap.Page.Items), snap.Changed)
		}
		if count > 50 && (snap.Page.NextCursor == nil || *snap.Page.NextCursor != "job-49") {
			t.Fatal("invalid history cursor")
		}
		for i, taskID := range history {
			if snap.Changed[i].ID != taskID || snap.Changed[i].Status != "succeeded" {
				t.Fatal("wrong historical task", snap.Changed[i])
			}
		}
	}
	subscribe(listener, "listener-mine", 204)
	check(listener, "listener-mine", true, 51)
	subscribe(admin, "admin-all", 204)
	check(admin, "admin-all", true, 51)
	queue.oldJobFinished.Store(true)
	s.NotifyRefreshTask("listener", "job-50")
	check(listener, "listener-mine", false, 50, "job-50")
	check(admin, "admin-all", false, 50, "job-50")
	queue.oldJobDeleted.Store(true)
	s.NotifyTask("admin", "job-50")
	check(listener, "listener-mine", true, 50)
	check(admin, "admin-all", true, 50)
	for i := range 201 {
		s.NotifyRefreshTask("listener", fmt.Sprintf("burst-%d", i))
	}
	check(listener, "listener-mine", true, 50)
	listener.CloseNow()
	reconnected := connectControl(t, host, s)
	subscribe(reconnected, "listener-reconnect", 204)
	check(reconnected, "listener-reconnect", true, 50)
}
