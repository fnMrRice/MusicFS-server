package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

type taskHTTPService struct{ items []tasks.Task }

func (s *taskHTTPService) List(_ context.Context, owner, _ string, _ int) (tasks.Page, error) {
	page := tasks.Page{Items: []tasks.Task{}}
	for _, task := range s.items {
		if owner == "" || task.OwnerID == owner {
			page.Items = append(page.Items, task)
			page.ActiveCount++
		}
	}
	return page, nil
}
func (s *taskHTTPService) Get(_ context.Context, owner, id string) (tasks.Task, error) {
	for _, task := range s.items {
		if task.ID == id && (owner == "" || owner == task.OwnerID) {
			return task, nil
		}
	}
	return tasks.Task{}, domain.Fail("NOT_FOUND", "Task not found")
}
func (s *taskHTTPService) Pause(ctx context.Context, owner, id string) (tasks.Task, error) {
	task, err := s.Get(ctx, owner, id)
	task.Status = "paused"
	return task, err
}
func (s *taskHTTPService) Resume(ctx context.Context, owner, id string) (tasks.Task, error) {
	task, err := s.Get(ctx, owner, id)
	task.Status = "queued"
	return task, err
}
func (s *taskHTTPService) Delete(ctx context.Context, owner, id string) error {
	_, err := s.Get(ctx, owner, id)
	return err
}
func (s *taskHTTPService) Cancel(ctx context.Context, owner, id string) (tasks.Task, error) {
	task, err := s.Get(ctx, owner, id)
	if err == nil {
		task.Status = "cancelled"
		task.Phase = "finished"
		task.CancelRequested = true
		task.Cancellable = false
	}
	return task, err
}

func TestTaskQueueValidatesTokenAndQuery(t *testing.T) {
	server, _ := testServer()
	service := &taskHTTPService{items: []tasks.Task{{ID: strings.Repeat("a", 48), OwnerID: domain.LibraryScope}}}
	server.RegisterTasks(service)
	for _, tc := range []struct {
		method, path, body string
		signed             bool
		want               int
	}{
		{"GET", "/tasks", "", false, 401}, {"GET", "/tasks", "", true, 200}, {"GET", "/tasks?scope=all", "", true, 400},
		{"GET", "/tasks?limit=0", "", true, 400}, {"GET", "/tasks?limit=201", "", true, 400}, {"GET", "/tasks?ownerId=other", "", true, 400},
		{"POST", "/tasks/" + service.items[0].ID + "/cancel", "{}", true, 200}, {"POST", "/tasks/" + service.items[0].ID + "/cancel", "{}", false, 401},
		{"POST", "/tasks/" + service.items[0].ID + "/pause", "{}", false, 401},
		{"POST", "/tasks/" + service.items[0].ID + "/pause", `{"ownerId":"other"}`, true, 400},
		{"POST", "/tasks/" + service.items[0].ID + "/resume", "{}", false, 401},
		{"POST", "/tasks/" + service.items[0].ID + "/resume", "null", true, 400},
		{"DELETE", "/tasks/" + service.items[0].ID, "", false, 401},
		{"DELETE", "/tasks/" + service.items[0].ID + "?ownerId=other", "", true, 400},
		{"DELETE", "/tasks/" + service.items[0].ID, "{}", true, 400},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		if tc.signed {
			r.Header.Set("Authorization", "Bearer "+testToken)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}
