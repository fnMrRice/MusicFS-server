package api

import (
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"net/http"

	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func (s *Server) registerPlaylistSelection(service *playlists.AggregateService) {
	s.Handle("POST /api/v1/playlists/selection", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			AddedFrom *playlists.AddedFrom    `json:"addedFrom,omitempty"`
			Name      *string                 `json:"name"`
			Selection *library.TrackSelection `json:"selection"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.Name == nil || input.Selection == nil || !input.AddedFrom.Valid() {
			return playlists.Invalid()
		}
		result, err := service.CreatePlaylistSelection(r.Context(), domain.LibraryScope, playlists.CreateSelectionRequest{Name: *input.Name, Selection: *input.Selection, AddedFrom: input.AddedFrom}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusCreated, result)
	})
	s.Handle("POST /api/v1/playlists/{id}/selection", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			AddedFrom        *playlists.AddedFrom    `json:"addedFrom,omitempty"`
			ExpectedRevision *int64                  `json:"expectedRevision"`
			Selection        *library.TrackSelection `json:"selection"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.ExpectedRevision == nil || input.Selection == nil || !input.AddedFrom.Valid() {
			return playlists.Invalid()
		}
		result, err := service.AppendPlaylistSelection(r.Context(), domain.LibraryScope, r.PathValue("id"), playlists.AppendSelectionRequest{ExpectedRevision: *input.ExpectedRevision, Selection: *input.Selection, AddedFrom: input.AddedFrom}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
}
