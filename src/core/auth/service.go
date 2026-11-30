package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

type attempt struct {
	count int
	since time.Time
}

// Service 只持有部署令牌的摘要及浏览器票据。更换令牌后旧票据自动失效。
type Service struct {
	tokenHash [32]byte
	cookie    string
	origins   map[string]bool
	mu        sync.Mutex
	failures  map[string]attempt
}

func New(token string, origins []string) *Service {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("MusicFS browser access v1"))
	s := &Service{tokenHash: sha256.Sum256([]byte(token)), cookie: base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), origins: map[string]bool{}, failures: map[string]attempt{}}
	for _, origin := range origins {
		s.origins[origin] = true
	}
	return s
}

func (s *Service) OriginAllowed(origin string) bool { return origin != "" && s.origins[origin] }
func (s *Service) BrowserTicket() string            { return s.cookie }
func (s *Service) ValidTicket(value string) bool {
	return subtle.ConstantTimeCompare([]byte(value), []byte(s.cookie)) == 1
}

func (s *Service) Verify(token, remote string) error {
	provided := sha256.Sum256([]byte(token))
	if token != "" && subtle.ConstantTimeCompare(provided[:], s.tokenHash[:]) == 1 {
		return nil
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.failures[remote]
	if now.Sub(a.since) >= time.Minute {
		a = attempt{since: now}
	}
	if a.count >= 5 {
		return domain.Fail("RATE_LIMITED", "Too many invalid token attempts")
	}
	if len(s.failures) >= 1024 {
		for key, attempt := range s.failures {
			if now.Sub(attempt.since) >= time.Minute {
				delete(s.failures, key)
			}
		}
		if len(s.failures) >= 1024 {
			return domain.Fail("RATE_LIMITED", "Too many invalid token attempts")
		}
	}
	a.count++
	s.failures[remote] = a
	return domain.Fail("AUTH_REQUIRED", "Invalid access token")
}
