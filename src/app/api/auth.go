package api

import (
	"net"
	"net/http"
	"strings"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/core/version"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) error {
	ready := s.options.Ready == nil || s.options.Ready()
	status := http.StatusOK
	if strings.HasSuffix(r.URL.Path, "/ready") && !ready {
		status = http.StatusServiceUnavailable
	}
	return WriteJSON(w, status, struct {
		Product       string `json:"product"`
		InstanceID    string `json:"instanceId"`
		ServerVersion string `json:"serverVersion"`
		APIVersion    string `json:"apiVersion"`
		Ready         bool   `json:"ready"`
	}{"MusicFS", s.options.InstanceID, version.Server, "1", ready})
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("Authorization") != "" {
		http.SetCookie(w, s.cookie(s.options.Auth.BrowserTicket(), 0))
	}
	return WriteJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) authorize(r *http.Request, mutation bool) error {
	auth := s.options.Auth
	if auth == nil {
		return domain.Fail("TEMPORARY_FAILURE", "Authentication service is unavailable")
	}
	origin := r.Header.Get("Origin")
	header := r.Header.Get("Authorization")
	if origin != "" && !auth.OriginAllowed(origin) {
		return domain.Fail("ACCESS_DENIED", "Origin is not allowed")
	}
	if header != "" {
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > 4096 || strings.ContainsAny(token, " \t\r\n") {
			return domain.Fail("AUTH_REQUIRED", "A Bearer token is required")
		}
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			remote = r.RemoteAddr
		}
		if err := auth.Verify(token, remote); err != nil {
			return err
		}
	} else {
		cookie, err := r.Cookie(CookieName)
		if err != nil || !auth.ValidTicket(cookie.Value) {
			return domain.Fail("AUTH_REQUIRED", "A login token is required")
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !auth.OriginAllowed(origin) {
			return domain.Fail("ACCESS_DENIED", "Origin is required for cookie-authenticated changes")
		}
	}
	if mutation && s.options.Ready != nil && !s.options.Ready() {
		return domain.Fail("TEMPORARY_FAILURE", "Server is draining")
	}
	return nil
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) error {
	http.SetCookie(w, s.cookie("", -1))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: value, Path: "/api/v1", MaxAge: maxAge, HttpOnly: true, Secure: s.options.SecureCookie, SameSite: http.SameSiteStrictMode}
}
