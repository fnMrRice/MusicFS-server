package api

import (
	"bytes"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

// RegisterWorks 注册作品资料端点，作品包的检查和导入使用单独的端点。
func (s *Server) RegisterWorks(service *works.Service) {
	s.Handle("GET /api/v1/content-types", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": service.ContentTypes()})
	})
	s.Handle("GET /api/v1/works", true, false, func(w http.ResponseWriter, r *http.Request) error {
		query, err := workQuery(r)
		if err != nil {
			return err
		}
		limit := query.Limit
		query.Limit++
		items, err := service.Works(r.Context(), domain.LibraryScope, query)
		if err != nil {
			return err
		}
		var next *string
		if len(items) > limit {
			items = items[:limit]
			next = &items[len(items)-1].ID
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": items, "nextAfter": next})
	})
	const maxCreateBytes = MaxRequestBytes + (works.MaxCoverBytes+2)/3*4 + works.MaxDiscPayload + 64
	s.registerBounded("POST /api/v1/works", true, true, s.options.ControlTimeout, maxCreateBytes, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			ContentType *string `json:"contentType"`
			CoverImage  string  `json:"coverImage"`
			CoverURL    string  `json:"coverUrl"`
			DiscTOC     string  `json:"discToc"`
			workFieldsInput
		}
		input.ShowInTrackList = new(bool)
		if err := decodeJSONLimit(w, r, &input, maxCreateBytes); err != nil {
			return err
		}
		if input.ContentType == nil || !input.valid() || (input.CoverURL != "" && !scraper.AllowsImageURL(input.CoverURL, s.scraperImageHosts)) {
			return invalidWorkInput()
		}
		result, err := service.CreateWork(r.Context(), domain.LibraryScope, works.CreateRequest{
			Discs: input.Discs, ContentType: *input.ContentType, Title: *input.Title, Description: *input.Description,
			CoverImage: input.CoverImage, CoverURL: input.CoverURL, DiscTOC: input.DiscTOC,
			ShowInTrackList: *input.ShowInTrackList,
			ExternalIDs:     *input.ExternalIDs, Credits: *input.Credits, Tags: *input.Tags,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusCreated, result)
	})
	s.Handle("GET /api/v1/works/{id}/cover", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		data, mime, err := service.WorkCover(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", mime)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		return nil
	})
	s.Handle("GET /api/v1/works/{id}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		result, err := service.Work(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("DELETE /api/v1/works/{id}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		if err := service.DeleteWork(r.Context(), domain.LibraryScope, r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.Handle("POST /api/v1/database/cleanup", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		count, err := service.PurgeDeletedWorks(r.Context(), domain.LibraryScope)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, map[string]int64{"deletedWorks": count})
	})
	const maxUpdateBytes = MaxRequestBytes + works.MaxDiscPayload
	s.registerBounded("PUT /api/v1/works/{id}", true, true, s.options.ControlTimeout, maxUpdateBytes, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			ExpectedRevision *int64 `json:"expectedRevision"`
			workFieldsInput
		}
		input.ShowInTrackList = new(bool)
		if err := decodeJSONLimit(w, r, &input, maxUpdateBytes); err != nil {
			return err
		}
		if input.ExpectedRevision == nil || !input.valid() {
			return invalidWorkInput()
		}
		result, err := service.UpdateWork(r.Context(), domain.LibraryScope, r.PathValue("id"), works.UpdateRequest{
			Discs: input.Discs, ExpectedRevision: *input.ExpectedRevision, Title: *input.Title, Description: *input.Description,
			ShowInTrackList: *input.ShowInTrackList,
			ExternalIDs:     *input.ExternalIDs, Credits: *input.Credits, Tags: *input.Tags,
		}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
}

type workFieldsInput struct {
	Discs           workDiscsInput      `json:"discs,omitempty"`
	ShowInTrackList *bool               `json:"showInTrackList"`
	Title           *string             `json:"title"`
	Description     *string             `json:"description"`
	ExternalIDs     *[]works.ExternalID `json:"externalIds"`
	Credits         *[]works.Credit     `json:"credits"`
	Tags            *[]string           `json:"tags"`
}

func (input workFieldsInput) valid() bool {
	return input.Title != nil && input.Description != nil && input.ExternalIDs != nil && input.Credits != nil && input.Tags != nil && input.ShowInTrackList != nil
}

func workQuery(r *http.Request) (works.Query, error) {
	query := works.Query{Limit: 50}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return query, invalidWorkInput()
	}
	for key, list := range values {
		if len(list) != 1 || list[0] == "" {
			return query, invalidWorkInput()
		}
		switch key {
		case "contentType":
			query.ContentType = list[0]
		case "packageKind":
			query.PackageKind = list[0]
		case "q":
			query.Q = list[0]
		case "tag":
			query.Tag = list[0]
		case "credit":
			query.Credit = list[0]
		case "after":
			query.After = list[0]
		case "limit":
			query.Limit, err = strconv.Atoi(list[0])
			if err != nil || query.Limit < 1 || query.Limit > works.MaxPageSize {
				return query, invalidWorkInput()
			}
		default:
			return query, invalidWorkInput()
		}
	}
	return works.NormalizeQuery(query)
}

func invalidWorkInput() error {
	return domain.Fail("INVALID_ARGUMENT", "Invalid work fields or query parameters")
}
