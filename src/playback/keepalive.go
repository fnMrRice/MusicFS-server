package playback

import (
	"context"
	"encoding/json"
	"time"
)

func playbackExpiry() time.Time { return time.Now().UTC().Add(30 * time.Minute) }

// KeepAlive 延长播放资源的有效期，保留原音频流和播放尝试。
func (s *Service) KeepAlive(ctx context.Context, id string) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.find(id)
	if err != nil {
		return time.Time{}, err
	}
	description := a.description
	expiry := playbackExpiry()
	if !expiry.After(description.ExpiresAt) {
		return expiry, nil
	}
	description.ExpiresAt = expiry
	raw, err := json.Marshal(description)
	if err != nil {
		return time.Time{}, err
	}
	if err := s.repo.PlaybackSave(ctx, id, raw, "active", expiry); err != nil {
		return time.Time{}, err
	}
	a.description.ExpiresAt = expiry
	return expiry, nil
}
