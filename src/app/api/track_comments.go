package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/plugins/commentavatars"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
)

type commentCatalog interface {
	MusicTrackForSource(context.Context, string, string) (music.Track, error)
}

func (s *Server) RegisterTrackComments(service *onlinehost.Service, catalog commentCatalog, avatars *commentavatars.Cache) {
	s.HandleMediaDelivery("GET /api/v1/comment-avatars/{key}", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := onlineQuery(r); err != nil {
			return err
		}
		return avatars.Serve(w, r)
	})
	s.Handle("GET /api/v1/source-tracks/{id}/comment-sources", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if _, err := onlineQuery(r); err != nil {
			return err
		}
		id := r.PathValue("id")
		track, err := catalog.MusicTrackForSource(r.Context(), domain.LibraryScope, id)
		if err != nil {
			return err
		}
		items, err := service.CommentSources(r.Context(), domain.LibraryScope, id, track.Sources)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		return WriteJSON(w, http.StatusOK, struct {
			Items []onlinehost.CommentSource `json:"items"`
		}{items})
	})
	s.Handle("GET /api/v1/online-instances/{id}/tracks/{externalId}/comments", true, false, func(w http.ResponseWriter, r *http.Request) error {
		query, err := onlineQuery(r, "sort", "cursor", "limit")
		if err != nil {
			return err
		}
		limit, err := onlineLimit(query)
		if err != nil {
			return err
		}
		sort := query.Get("sort")
		if query.Has("cursor") && query.Get("cursor") == "" {
			return domain.Fail("INVALID_ARGUMENT", "Missing comment cursor")
		}
		if !query.Has("sort") {
			sort = "hot"
		}
		page, err := service.TrackComments(r.Context(), domain.LibraryScope, r.PathValue("id"), online.CommentQuery{
			ExternalID: r.PathValue("externalId"), Sort: sort, Cursor: query.Get("cursor"), Limit: limit,
		})
		if err != nil {
			return err
		}
		page.RegisterAvatars(avatars.Register)
		w.Header().Set("Cache-Control", "private, no-store")
		return WriteJSON(w, http.StatusOK, page)
	})
	s.Handle("POST /api/v1/online-instances/{id}/tracks/{externalId}/comments", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if _, err := onlineQuery(r); err != nil {
			return err
		}
		var input struct {
			AccountID       string          `json:"accountId"`
			AccountRevision string          `json:"accountRevision"`
			Content         string          `json:"content"`
			ReplyTo         json.RawMessage `json:"replyTo"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		// 回复目标无效时拒绝请求，避免误发为独立评论。
		var replyTo string
		if input.ReplyTo != nil && (json.Unmarshal(input.ReplyTo, &replyTo) != nil || replyTo == "") {
			return domain.Fail("INVALID_ARGUMENT", "Invalid comment reply target")
		}
		receipt, err := service.PostTrackComment(r.Context(), domain.LibraryScope, r.PathValue("id"), online.CommentPost{
			ExternalID: r.PathValue("externalId"), AccountID: input.AccountID, AccountRevision: input.AccountRevision,
			Content: input.Content, ReplyTo: replyTo,
		})
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, receipt)
	})
}
