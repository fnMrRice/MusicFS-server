package auth_test

import (
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"testing"
)

func TestSingleAccessTokenAndTicketRotation(t *testing.T) {
	s := auth.New("test-token", []string{"https://music.example"})
	if s.Verify("test-token", "local") != nil || s.Verify("invalid", "local") == nil {
		t.Fatal("invalid bearer validation")
	}
	if s.OriginAllowed("") || s.OriginAllowed("https://unknown.example") || !s.OriginAllowed("https://music.example") {
		t.Fatal("invalid origin validation")
	}
	ticket := s.BrowserTicket()
	if ticket == "test-token" || !s.ValidTicket(ticket) || s.ValidTicket("test-token") || s.ValidTicket("") {
		t.Fatal("invalid browser ticket")
	}
	if auth.New("next-token", nil).ValidTicket(ticket) {
		t.Fatal("rotation accepted old browser ticket")
	}
}
