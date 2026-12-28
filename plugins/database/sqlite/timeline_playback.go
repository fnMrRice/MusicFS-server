package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
)

type playbackSegments struct {
	Cue     *cuesheet.Segment  `json:"cue,omitempty"`
	CueNext []cuesheet.Segment `json:"cueNext,omitempty"`
}

// 恢复时需要保留每首曲目的边界，即使移动分界不影响整段音频的范围。
func (s playbackSegments) matches(raw []byte) bool {
	var next playbackSegments
	if json.Unmarshal(raw, &next) != nil || !s.Cue.Equal(next.Cue) || len(s.CueNext) != len(next.CueNext) {
		return false
	}
	if _, err := cuesheet.Merge(next.Cue, next.CueNext); err != nil {
		return false
	}
	for i := range s.CueNext {
		if !s.CueNext[i].Equal(&next.CueNext[i]) {
			return false
		}
	}
	return true
}

func (s *Store) CommitRecovery(ctx context.Context, c timeline.Commit) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = recoveryCurrent(ctx, tx, c); err != nil {
		return err
	}
	if _, err = timelineTarget(ctx, tx, c.Owner, c.Check.From); err != nil {
		return err
	}
	if _, err = timelineTarget(ctx, tx, c.Owner, c.Check.To); err != nil {
		return err
	}
	if c.Continue {
		position := c.Check.PositionMs
		if c.Check.From != c.Check.To {
			var evidence timeline.Evidence
			if evidence, err = checkTimeline(ctx, tx, c.Owner, c.Check); err != nil {
				return err
			}
			if position, err = evidence.Map(c.Check); err != nil {
				return err
			}
		}
		if err = verifyRecoveryDescription(c, position); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE playback_sessions SET description=? WHERE id=? AND state='active'", c.Description, c.SessionID)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO idempotency VALUES(?,?,?,?,?,?)", domain.LibraryScope, c.Route, c.Key, c.Digest, c.Result, c.ExpiresAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func verifyRecoveryDescription(c timeline.Commit, position int64) error {
	var output struct {
		SessionID        string    `json:"sessionId"`
		AttemptID        string    `json:"attemptId"`
		AssetID          string    `json:"assetId"`
		PositionOriginMs int64     `json:"positionOriginMs"`
		ExpiresAt        time.Time `json:"expiresAt"`
		DeliveryMode     string    `json:"deliveryMode"`
		SeekMode         string    `json:"seekMode"`
	}
	if json.Unmarshal(c.Description, &output) != nil || output.SessionID != c.SessionID || output.AttemptID == "" || output.AttemptID == c.PreviousAttemptID || output.AssetID != c.Check.To.AssetID || output.PositionOriginMs != position || !output.ExpiresAt.Equal(c.ExpiresAt) || output.DeliveryMode != "processed" || output.SeekMode != "timeRestart" {
		return domain.Fail("CONFLICT", "Recovery description differs from its validated mapping")
	}
	return nil
}
func recoveryCurrent(ctx context.Context, tx *sql.Tx, c timeline.Commit) error {
	var raw []byte
	var expiry string
	err := tx.QueryRowContext(ctx, "SELECT description,expires_at FROM playback_sessions WHERE id=? AND state='active'", c.SessionID).Scan(&raw, &expiry)
	if err != nil {
		return domain.Fail("SESSION_EXPIRED", "Playback session is no longer active")
	}
	until, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil || !time.Now().Before(until) || !until.Equal(c.ExpiresAt) {
		return domain.Fail("SESSION_EXPIRED", "Playback session expired")
	}
	var description struct {
		playbackSegments
		AttemptID string `json:"attemptId"`
		AssetID   string `json:"assetId"`
	}
	if err = json.Unmarshal(raw, &description); err != nil {
		return err
	}
	if description.AttemptID != c.PreviousAttemptID || description.AssetID != c.Check.From.AssetID {
		return domain.Fail("CONFLICT", "Playback recovery attempt changed")
	}
	if c.Continue {
		if _, err := cuesheet.Merge(description.Cue, description.CueNext); err != nil ||
			(description.Cue != nil && c.Check.From != c.Check.To) || !description.matches(c.Description) {
			return domain.Fail("CONFLICT", "Playback recovery segment changed")
		}
		// 同源恢复重试直接返回幂等结果，不能借此替换已核验的分轨。
		if c.Check.From == c.Check.To && !bytes.Equal(c.Description, c.Result) && !description.matches(c.Result) {
			return domain.Fail("CONFLICT", "Playback recovery result changed segment boundaries")
		}
	}
	return nil
}

var _ timeline.Repository = (*Store)(nil)
