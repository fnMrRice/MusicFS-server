package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/playback/stream"
)

func (s *Server) RegisterPlayback(service *playback.Service) {
	s.registerTimeline(service)
	s.registerDownloadDirectory(service)
	s.Handle("POST /api/v1/playback/sessions/{id}/keepalive", true, true, func(w http.ResponseWriter, r *http.Request) error {
		expiry, err := service.KeepAlive(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, struct {
			ExpiresAt time.Time `json:"expiresAt"`
		}{expiry})
	})
	s.Handle("GET /api/v1/playback/sessions/{id}/attempts/{attempt}/output-profile", true, false, func(w http.ResponseWriter, r *http.Request) error {
		profile, err := service.AttemptOutputProfile(r.Context(), r.PathValue("id"), r.PathValue("attempt"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, profile)
	})
	s.Handle("DELETE /api/v1/source-tracks/{sourceId}/downloads/{versionId}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if err := service.DeleteOnlineDownload(r.Context(), domain.LibraryScope, r.PathValue("sourceId"), r.PathValue("versionId")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.Handle("POST /api/v1/playback/sessions", true, true, func(w http.ResponseWriter, r *http.Request) error {
		request, err := decodeCreate(w, r)
		if err != nil {
			return err
		}
		d, err := service.Create(r.Context(), request, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusCreated, d)
	})
	s.Handle("DELETE /api/v1/playback/sessions/{id}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		if err := service.Stop(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	for _, operation := range []string{"seek", "recover"} {
		s.Handle("POST /api/v1/playback/sessions/{id}/"+operation, true, true, func(w http.ResponseWriter, r *http.Request) error {
			request, err := decodeControl(w, r, operation)
			if err != nil {
				return err
			}
			d, err := service.Control(r.Context(), r.PathValue("id"), operation, request, r.Header.Get("Idempotency-Key"))
			if err != nil {
				return err
			}
			return WriteJSON(w, http.StatusOK, d)
		})
	}
	s.HandleStream("GET /api/v1/playback/sessions/{id}/attempts/{attempt}/stream", func(w http.ResponseWriter, r *http.Request) error {
		media, err := service.OpenStream(r.Context(), r.PathValue("id"), r.PathValue("attempt"), r.Method == http.MethodHead)
		if err != nil {
			return err
		}
		return stream.Serve(w, r, media)
	})
}

func decodeControl(w http.ResponseWriter, r *http.Request, operation string) (playback.ControlRequest, error) {
	var request playback.ControlRequest
	var position *int64
	if operation == "seek" {
		var wire struct {
			AttemptID  string `json:"attemptId"`
			PositionMs *int64 `json:"positionMs"`
		}
		if err := DecodeJSON(w, r, &wire); err != nil {
			return request, err
		}
		request.AttemptID, position = wire.AttemptID, wire.PositionMs
	} else {
		var wire struct {
			AttemptID     string `json:"attemptId"`
			PositionMs    *int64 `json:"positionMs"`
			ObservedError *struct {
				Code          *string                 `json:"code"`
				Message       *string                 `json:"message"`
				OutputProfile *playback.OutputProfile `json:"outputProfile,omitempty"`
			} `json:"observedError"`
		}
		if err := DecodeJSON(w, r, &wire); err != nil {
			return request, err
		}
		observed := wire.ObservedError
		if observed == nil || observed.Code == nil || observed.Message == nil || len(*observed.Code) > 128 || len(*observed.Message) > 1024 {
			return request, domain.Fail("INVALID_ARGUMENT", "A bounded observedError is required")
		}
		request.AttemptID, position = wire.AttemptID, wire.PositionMs
		request.ObservedError = &playback.ObservedError{Code: *observed.Code, Message: *observed.Message, OutputProfile: observed.OutputProfile}
	}
	if request.AttemptID == "" || position == nil || *position < 0 {
		return request, domain.Fail("INVALID_ARGUMENT", "attemptId and a nonnegative positionMs are required")
	}
	request.PositionMs = *position
	return request, nil
}

func decodeCreate(w http.ResponseWriter, r *http.Request) (playback.CreateRequest, error) {
	var request playback.CreateRequest
	var wire struct {
		Cue            json.RawMessage `json:"cue"`
		CueNext        json.RawMessage `json:"cueNext"`
		TrackID        string          `json:"trackId"`
		ForcedSourceID string          `json:"forcedSourceTrackId"`
		SourceTrackID  string          `json:"sourceTrackId"`
		Capabilities   *struct {
			HTMLAudio  json.RawMessage `json:"htmlAudio"`
			NativeHTTP json.RawMessage `json:"nativeHttp"`
			Formats    *[]struct {
				MIME    string  `json:"mime"`
				CanPlay *string `json:"canPlay"`
			} `json:"formats"`
		} `json:"capabilities"`
		Preferences *playback.Preferences `json:"preferences"`
	}
	if err := DecodeJSON(w, r, &wire); err != nil {
		return request, err
	}
	if wire.SourceTrackID == "" || wire.Capabilities == nil || wire.Capabilities.Formats == nil || wire.Preferences == nil {
		return request, domain.Fail("INVALID_ARGUMENT", "sourceTrackId, capabilities, and preferences are required")
	}
	request.TrackID, request.ForcedSourceID = wire.TrackID, wire.ForcedSourceID
	if wire.Cue != nil && (json.Unmarshal(wire.Cue, &request.Cue) != nil || request.Cue == nil) {
		return request, domain.Fail("INVALID_ARGUMENT", "Invalid CUE segment")
	}
	if wire.CueNext != nil && (json.Unmarshal(wire.CueNext, &request.CueNext) != nil || len(request.CueNext) == 0) {
		return request, domain.Fail("INVALID_ARGUMENT", "Invalid CUE continuation")
	}
	request.SourceTrackID, request.Preferences = wire.SourceTrackID, *wire.Preferences
	if execution := request.Preferences.DSPExecution; (execution != "" && execution != "client") || request.Preferences.GainDB != 0 {
		return request, domain.Fail("INVALID_ARGUMENT", "Audio effects run on the playback client")
	}
	request.Preferences.DSPExecution = "client"
	caps := wire.Capabilities
	switch {
	case string(caps.HTMLAudio) == "true" && caps.NativeHTTP == nil:
		request.Capabilities.HTMLAudio = true
	case string(caps.NativeHTTP) == "true" && caps.HTMLAudio == nil:
		request.Capabilities.NativeHTTP = true
	default:
		return request, domain.Fail("INVALID_ARGUMENT", "Declare exactly one playback transport")
	}
	request.Capabilities.Formats = []playback.Format{}
	if len(*wire.Capabilities.Formats) > 32 {
		return request, domain.Fail("INVALID_ARGUMENT", "Too many audio format declarations")
	}
	for _, format := range *wire.Capabilities.Formats {
		if format.MIME == "" || format.CanPlay == nil || (*format.CanPlay != "" && *format.CanPlay != "maybe" && *format.CanPlay != "probably") {
			return request, domain.Fail("INVALID_ARGUMENT", "Invalid audio format declaration")
		}
		request.Capabilities.Formats = append(request.Capabilities.Formats, playback.Format{MIME: format.MIME, CanPlay: *format.CanPlay})
	}
	return request, nil
}
