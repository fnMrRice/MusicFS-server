package api

import (
	"encoding/json"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"net/http"
	"net/url"
	"strconv"

	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
)

func (s *Server) RegisterPersonal(service *personal.Service) {
	s.Handle("GET /api/v1/library/content-history/{type}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.RawQuery != "" {
			return personal.Invalid()
		}
		items, err := service.ContentHistory(r.Context(), domain.LibraryScope, r.PathValue("type"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.Handle("POST /api/v1/library/favorites/batch", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			Selection *library.TrackSelection `json:"selection"`
			Favorite  *bool                   `json:"favorite"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		if input.Selection == nil || input.Favorite == nil {
			return personal.Invalid()
		}
		result, err := service.SetFavoritesSelection(r.Context(), domain.LibraryScope, *input.Selection, *input.Favorite)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, result)
	})
	for _, kind := range []string{personal.Favorites, personal.Recent} {
		s.Handle("GET /api/v1/library/"+kind, true, false, func(w http.ResponseWriter, r *http.Request) error {
			limit, cursor, err := personalPagination(r)
			if err != nil {
				return err
			}
			p, err := service.PersonalCollection(r.Context(), domain.LibraryScope, kind, cursor, limit)
			if err != nil {
				return err
			}
			for i := range p.Items {
				p.Items[i].MusicTrack = publicTrack(p.Items[i].MusicTrack)
			}
			return WriteJSON(w, http.StatusOK, p)
		})
		for _, suffix := range []string{"", "/{id}"} {
			s.Handle("DELETE /api/v1/library/"+kind+suffix, true, true, func(w http.ResponseWriter, r *http.Request) error {
				if err := service.DeletePersonalCollection(r.Context(), domain.LibraryScope, kind, r.PathValue("id")); err != nil {
					return err
				}
				w.WriteHeader(http.StatusNoContent)
				return nil
			})
		}
	}
	s.Handle("PUT /api/v1/library/favorites/{id}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var entry personal.Entry
		var err error
		if r.ContentLength == 0 {
			entry, err = service.PutFavorite(r.Context(), domain.LibraryScope, r.PathValue("id"))
		} else {
			var input struct {
				Source json.RawMessage `json:"forcedSourceTrackId"`
			}
			if err = DecodeJSON(w, r, &input); err != nil {
				return err
			}
			var source *string
			if len(input.Source) == 0 || json.Unmarshal(input.Source, &source) != nil || source != nil && !personal.ValidID(*source) {
				return personal.Invalid()
			}
			entry, err = service.SetFavoriteSource(r.Context(), domain.LibraryScope, r.PathValue("id"), source)
		}
		if err != nil {
			return err
		}
		entry.MusicTrack = publicTrack(entry.MusicTrack)
		return WriteJSON(w, http.StatusOK, entry)
	})
	s.Handle("POST /api/v1/library/recently-played", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct {
			SourceTrackID     string `json:"sourceTrackId"`
			PlaybackSessionID string `json:"playbackSessionId"`
			AttemptID         string `json:"attemptId"`
		}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		entry, err := service.RecordPlaybackStarted(r.Context(), personal.PlaybackStarted{
			SourceTrackID: input.SourceTrackID, PlaybackSessionID: input.PlaybackSessionID, AttemptID: input.AttemptID,
		})
		if err != nil {
			return err
		}
		entry.MusicTrack = publicTrack(entry.MusicTrack)
		return WriteJSON(w, http.StatusOK, entry)
	})
}

func personalPagination(r *http.Request) (int, string, error) {
	limit, cursor := 50, ""
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, "", personal.Invalid()
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" {
			return 0, "", personal.Invalid()
		}
		switch key {
		case "limit":
			value, err := strconv.Atoi(values[0])
			if err != nil || value < 1 || value > 100 || strconv.Itoa(value) != values[0] {
				return 0, "", personal.Invalid()
			}
			limit = value
		case "cursor":
			cursor = values[0]
		default:
			return 0, "", personal.Invalid()
		}
	}
	return limit, cursor, nil
}
