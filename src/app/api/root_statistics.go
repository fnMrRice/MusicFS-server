package api

import (
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"net/http"

	"github.com/fnMrRice/MusicFS-server/src/library"
)

func (s *Server) registerRootStatistics(service *library.Service) {
	s.Handle("GET /api/v1/provider-instances/{id}/root-statistics", true, false, func(w http.ResponseWriter, r *http.Request) error {
		statistics, err := service.RootStatistics(r.Context(), domain.LibraryScope, r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, statistics)
	})
}
