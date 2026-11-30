package api

import (
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func (s *Server) RegisterPlaylists(service *playlists.AggregateService) {
	s.registerPlaylistSelection(service)
	s.Handle("POST /api/v1/playlists", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input playlistInput
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.Name == nil || input.Bindings == nil {
			return playlists.Invalid()
		}
		result, err := service.CreatePlaylist(r.Context(), domain.LibraryScope, playlists.CreatePlaylistRequest{Name: *input.Name, Bindings: *input.Bindings}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusCreated, result)
	})
	s.Handle("GET /api/v1/playlists", true, false, func(w http.ResponseWriter, r *http.Request) error {
		page, err := remotePagination(r, searchablePlaylistList)
		if err != nil {
			return err
		}
		if personal.ValidKind(page.kind) {
			p, err := service.Playlist(r.Context(), domain.LibraryScope, page.kind)
			if err != nil {
				return err
			}
			items := []playlists.Playlist{}
			if page.after < p.ID && strings.Contains(strings.ToLower(p.Name), strings.ToLower(page.query)) {
				items = append(items, p)
			}
			return WriteJSON(w, http.StatusOK, albumPage{items, nil})
		}
		items, err := service.SearchPlaylists(r.Context(), domain.LibraryScope, page.query, page.after, page.limit+1)
		if err != nil {
			return err
		}
		var next *string
		if len(items) > page.limit {
			items = items[:page.limit]
			next = &items[len(items)-1].ID
		}
		return WriteJSON(w, http.StatusOK, albumPage{items, next})
	})
	s.Handle("GET /api/v1/playlists/{id}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		result, err := service.Playlist(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("PUT /api/v1/playlists/{id}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			playlistInput
			Expected *int64 `json:"expectedRevision"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.Name == nil || input.Bindings == nil || input.Expected == nil || *input.Expected < 1 {
			return playlists.Invalid()
		}
		result, err := service.EditPlaylist(r.Context(), domain.LibraryScope, r.PathValue("id"), playlists.EditPlaylistRequest{ExpectedRevision: *input.Expected, Name: *input.Name, Bindings: *input.Bindings}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("POST /api/v1/playlists/{id}/rebuild", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			Expected *int64 `json:"expectedRuleRevision"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.Expected == nil || *input.Expected < 1 {
			return playlists.Invalid()
		}
		result, err := service.RebuildPlaylist(r.Context(), domain.LibraryScope, r.PathValue("id"), playlists.RebuildRequest{ExpectedRuleRevision: *input.Expected}, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, playlistSnapshotReceipt{result.PlaylistID, result.Revision, result.RuleRevision, result.HideRevision, result.MatchingRevision, result.Dependencies, result.NeedsConfirmation, result.CreatedAt})
	})
	s.Handle("GET /api/v1/playlists/{id}/snapshots/{revision}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		revision, err := remoteInteger(r.PathValue("revision"), 1, 1<<63-1)
		if err != nil {
			return err
		}
		page, err := remotePagination(r, personalSnapshot)
		if err != nil {
			return err
		}
		result, err := service.Page(r.Context(), domain.LibraryScope, r.PathValue("id"), revision, page.offset, page.limit, page.newest)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("GET /api/v1/playlists/{id}/changes", true, false, func(w http.ResponseWriter, r *http.Request) error {
		page, err := remotePagination(r, playlistList)
		if err != nil {
			return err
		}
		var after int64
		if page.after != "" {
			after, err = remoteInteger(page.after, 0, 1<<63-1)
			if err != nil {
				return err
			}
		}
		items, err := service.PlaylistChanges(r.Context(), domain.LibraryScope, r.PathValue("id"), after, page.limit+1)
		if err != nil {
			return err
		}
		var next *string
		if len(items) > page.limit {
			items = items[:page.limit]
			value := strconv.FormatInt(items[len(items)-1].Sequence, 10)
			next = &value
		}
		return WriteJSON(w, http.StatusOK, albumPage{items, next})
	})
	s.registerPlaylistHidden(service)
}

type playlistInput struct {
	Name     *string                      `json:"name"`
	Bindings *[]playlists.PlaylistBinding `json:"bindings"`
}

type playlistSnapshotReceipt struct {
	PlaylistID        string                 `json:"playlistId"`
	Revision          int64                  `json:"revision"`
	RuleRevision      int64                  `json:"ruleRevision"`
	HideRevision      int64                  `json:"hideRevision"`
	MatchingRevision  int64                  `json:"matchingRevision"`
	Dependencies      []playlists.Dependency `json:"dependencies"`
	NeedsConfirmation []string               `json:"needsConfirmation"`
	CreatedAt         time.Time              `json:"createdAt"`
}
