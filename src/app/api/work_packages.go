package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

func (s *Server) RegisterWorkPackages(service *workpackages.Service) {
	s.registerCDAlbumDraft(service)
	s.Handle("GET /api/v1/works/{id}/package-sources", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		items, err := service.Sources(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.packageRequest("GET /api/v1/works/{id}/package-directories", false, sourceaccess.PackageReadTimeout, func(w http.ResponseWriter, r *http.Request) error {
		input, err := packageSelection(r.URL.RawQuery)
		if err != nil {
			return err
		}
		result, err := service.Browse(r.Context(), domain.LibraryScope, r.PathValue("id"), input)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("GET /api/v1/works/{id}/packages", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		items, err := service.List(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.packageRequest("POST /api/v1/works/{id}/package-previews", true, sourceaccess.RemotePackageTimeout, func(w http.ResponseWriter, r *http.Request) error {
		var input workpackages.Selection
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		result, err := service.Preview(r.Context(), domain.LibraryScope, r.PathValue("id"), input)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.packageRequest("POST /api/v1/works/{id}/packages", true, sourceaccess.RemotePackageTimeout, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			PreviewID string `json:"previewId"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		result, err := service.Import(r.Context(), domain.LibraryScope, r.PathValue("id"), input.PreviewID, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.HandleMediaDelivery("GET /api/v1/works/{id}/packages/{packageId}/attachments/{nodeId}", func(w http.ResponseWriter, r *http.Request) error {
		return deliverWorkAttachment(w, r, domain.LibraryScope, service)
	})
}

// packageRequest 按目录浏览、资料预填或整包传输的时限设置请求与连接截止时间。
func (s *Server) packageRequest(pattern string, mutation bool, timeout time.Duration, handler Handler) {
	s.register(pattern, true, mutation, 0, func(w http.ResponseWriter, r *http.Request) error {
		if mutation && r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		controller := http.NewResponseController(w)
		deadline, _ := ctx.Deadline()
		for _, set := range []func(time.Time) error{controller.SetReadDeadline, controller.SetWriteDeadline} {
			if err := set(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return domain.Fail("TEMPORARY_FAILURE", "Package operation deadline could not be set")
			}
			defer set(time.Time{})
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBytes)
		return handler(w, r.WithContext(ctx))
	})
}

func packageSelection(raw string) (workpackages.Selection, error) {
	values, err := url.ParseQuery(raw)
	if err != nil || len(values) != 3 {
		return workpackages.Selection{}, invalidWorkInput()
	}
	for _, key := range []string{"providerInstanceId", "rootId", "path"} {
		if len(values[key]) != 1 || values[key][0] == "" {
			return workpackages.Selection{}, invalidWorkInput()
		}
	}
	return workpackages.Selection{ProviderID: values.Get("providerInstanceId"), RootID: values.Get("rootId"), Path: values.Get("path")}, nil
}
