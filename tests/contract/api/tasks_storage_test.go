package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/tasks"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestTaskQueueHTTPControlsPersistedRefresh(t *testing.T) {
	server, store, _ := libraryHTTP(t)
	cookie := login(t, server)
	service := tasks.New(store, nil, nil, nil)
	defer service.Close()
	server.RegisterTasks(service)
	plan := testkit.ScanPlan("316664dc-7106-5acd-8df7-88c9d0d9baef")
	if _, _, err := store.Enqueue(context.Background(), "admin", "316664dc-7106-5acd-8df7-88c9d0d9baef", plan, "ordinary-scan"); err != nil {
		t.Fatal(err)
	}
	plan.RefreshMetadata = true
	job, _, err := store.Enqueue(context.Background(), "admin", "316664dc-7106-5acd-8df7-88c9d0d9baef", plan, "explicit-refresh")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d: %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	w := request(http.MethodGet, "/api/v1/tasks", "", 200)
	testkit.ValidateHTTP(t, "TaskPage", w.Body.Bytes())
	var page tasks.Page
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != job.ID || page.ActiveCount != 1 {
		t.Fatal("queue included automatic scan or omitted refresh", page)
	}
	path := "/api/v1/tasks/" + job.ID
	request(http.MethodDelete, path, "", 409)
	for _, tc := range []struct{ action, status string }{
		{"pause", "paused"}, {"pause", "paused"}, {"resume", "queued"}, {"pause", "paused"},
		{"cancel", "cancelled"}, {"cancel", "cancelled"},
	} {
		w = request(http.MethodPost, path+"/"+tc.action, "{}", 200)
		testkit.ValidateHTTP(t, "Task", w.Body.Bytes())
		var task tasks.Task
		if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
			t.Fatal(err)
		}
		if task.Status != tc.status || task.ID != job.ID || task.CancelRequested != (tc.status == "cancelled") {
			t.Fatalf("unexpected task after %s: %+v", tc.action, task)
		}
	}
	request(http.MethodDelete, path, "", 204)
	request(http.MethodGet, path, "", 404)
	w = request(http.MethodGet, "/api/v1/tasks", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.ActiveCount != 0 {
		t.Fatal("deleted task remained in queue", page)
	}
}
