package api

import (
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"net/http"
)

func (s *Server) registerOnlineDisplay(service *onlinehost.Service) {
	s.Handle("POST /api/v1/online-instances/{id}/tracks/lookup", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if _, err := onlineQuery(r); err != nil {
			return err
		}
		var input struct {
			ExternalIDs []string `json:"externalIds"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		result, err := service.MetadataBatch(r.Context(), domain.LibraryScope, r.PathValue("id"), input.ExternalIDs)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	s.Handle("GET /api/v1/online-instances/{id}/playlists/{externalId}/tracks", true, false, func(w http.ResponseWriter, r *http.Request) error {
		query, err := onlineQuery(r, "limit", "cursor", "order")
		if err != nil {
			return err
		}
		if query.Has("order") && query.Get("order") != online.AddedDescending {
			return domain.Fail("INVALID_ARGUMENT", "Invalid playlist order")
		}
		limit, err := onlineLimit(query)
		if err != nil {
			return err
		}
		result, err := service.BrowsePlaylistTracks(r.Context(), domain.LibraryScope, r.PathValue("id"), online.PlaylistTracksRequest{ExternalID: r.PathValue("externalId"), Limit: limit, Cursor: query.Get("cursor"), Order: query.Get("order")})
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(result.Items))
		for _, item := range result.Items {
			if item.Track != nil {
				ids = append(ids, item.Track.ExternalID)
			}
		}
		downloads, err := s.pageDownloads(r, domain.LibraryScope, ids)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, struct {
			online.PlaylistTracksPage
			pageDownloads
		}{result, downloads})
	})
}
