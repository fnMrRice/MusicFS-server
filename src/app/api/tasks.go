package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

type tasksAPI interface {
	List(context.Context, string, string, int) (tasks.Page, error)
	Get(context.Context, string, string) (tasks.Task, error)
	Pause(context.Context, string, string) (tasks.Task, error)
	Resume(context.Context, string, string) (tasks.Task, error)
	Cancel(context.Context, string, string) (tasks.Task, error)
	Delete(context.Context, string, string) error
}

func (s *Server) RegisterTasks(service tasksAPI) {
	s.control.tasks = service
	s.Handle("GET /api/v1/tasks", true, false, func(w http.ResponseWriter, r *http.Request) error {
		query, err := taskQuery(r, true)
		if err != nil {
			return err
		}
		limit := 50
		if values, exists := query["limit"]; exists {
			value := values[0]
			limit, err = strconv.Atoi(value)
			if err != nil || limit < 1 || limit > 200 {
				return domain.Fail("INVALID_ARGUMENT", "Task limit must be between 1 and 200")
			}
		}
		page, err := service.List(r.Context(), domain.LibraryScope, query.Get("cursor"), limit)
		if err != nil {
			return err
		}
		for i := range page.Items {
			taskErrorID(&page.Items[i], RequestID(r))
		}
		return WriteJSON(w, http.StatusOK, page)
	})
	s.Handle("GET /api/v1/tasks/{id}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if _, err := taskQuery(r, false); err != nil {
			return err
		}
		task, err := service.Get(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		taskErrorID(&task, RequestID(r))
		return WriteJSON(w, http.StatusOK, task)
	})
	for action, update := range map[string]func(context.Context, string, string) (tasks.Task, error){
		"pause": service.Pause, "resume": service.Resume, "cancel": service.Cancel,
	} {
		s.Handle("POST /api/v1/tasks/{id}/"+action, true, true, func(w http.ResponseWriter, r *http.Request) error {
			if _, err := taskQuery(r, false); err != nil {
				return err
			}
			if err := DecodeJSON(w, r, &struct{}{}); err != nil {
				return err
			}
			task, err := update(r.Context(), domain.LibraryScope, r.PathValue("id"))
			if err != nil {
				return err
			}
			taskErrorID(&task, RequestID(r))
			return WriteJSON(w, http.StatusOK, task)
		})
	}
	s.Handle("DELETE /api/v1/tasks/{id}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if _, err := taskQuery(r, false); err != nil {
			return err
		}
		if r.ContentLength != 0 {
			return domain.Fail("INVALID_ARGUMENT", "Task deletion takes no request body")
		}
		if err := service.Delete(r.Context(), domain.LibraryScope, r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}

func taskQuery(r *http.Request, list bool) (url.Values, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, domain.Fail("INVALID_ARGUMENT", "Invalid task query encoding")
	}
	for key, values := range query {
		if len(values) != 1 || (!list || key != "cursor" && key != "limit") {
			return nil, domain.Fail("INVALID_ARGUMENT", "Invalid or repeated task parameter")
		}
	}
	if len(query.Get("cursor")) > 256 {
		return nil, domain.Fail("INVALID_ARGUMENT", "Invalid task cursor")
	}
	return query, nil
}

func taskErrorID(task *tasks.Task, requestID string) {
	if task.Error != nil {
		detail := *task.Error
		detail.RequestID = requestID
		task.Error = &detail
	}
}
