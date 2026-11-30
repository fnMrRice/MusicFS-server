package api

import (
	"net/http"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

func (s *Server) registerCDAlbumDraft(service *workpackages.Service) {
	const base = "/api/v1/cd-album-draft"
	s.Handle("GET "+base+"/package-sources", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return invalidWorkInput()
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": service.DraftSources(r.Context(), domain.LibraryScope)})
	})
	s.packageRequest("GET "+base+"/package-directories", false, sourceaccess.PackageReadTimeout, func(w http.ResponseWriter, r *http.Request) error {
		input, err := packageSelection(r.URL.RawQuery)
		if err != nil {
			return err
		}
		dirs, err := service.DraftDirectories(r.Context(), domain.LibraryScope, input)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, dirs)
	})
	s.packageRequest("POST "+base+"/inspect", true, 90*time.Second, func(w http.ResponseWriter, r *http.Request) error {
		var input workpackages.Selection
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		draft, err := service.InspectCDAlbum(r.Context(), domain.LibraryScope, input)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, draft)
	})
}
