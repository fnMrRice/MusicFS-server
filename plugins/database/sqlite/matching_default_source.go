package sqlite

import (
	"context"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
)

// SetDefaultSource 将默认版本作为独立的本人录音偏好持久化，不改动成员与资产。
func (s *Store) SetDefaultSource(ctx context.Context, owner string, request matching.DefaultSourceRequest, key string) (matching.Mutation, error) {
	if request.RecordingID == "" || len(request.RecordingID) > 128 {
		return matching.Mutation{}, domain.Fail("INVALID_ARGUMENT", "A recording ID is required")
	}
	if request.SourceTrackID != nil {
		if _, err := sourceIDs([]string{*request.SourceTrackID}); err != nil {
			return matching.Mutation{}, err
		}
	}
	m, replayed, err := s.beginMatching(ctx, owner, "default-source", key, request.ExpectedRevision, request)
	if err != nil {
		return matching.Mutation{}, err
	}
	defer m.tx.Rollback()
	if replayed {
		return m.result, nil
	}
	if request.SourceTrackID != nil {
		if err = visibleSources(ctx, m.tx, owner, []string{*request.SourceTrackID}); err != nil {
			return m.result, err
		}
	}
	id := request.RecordingID
	if err = checkMusicTrackActions(ctx, m.tx, owner, []string{id}); err != nil {
		return m.result, err
	}
	var standalone bool
	err = m.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM music_sources WHERE owner=? AND track_id=? AND id=track_id)", owner, id).Scan(&standalone)
	if err != nil {
		return m.result, err
	}
	if standalone {
		if request.SourceTrackID != nil && *request.SourceTrackID != id {
			return m.result, domain.Fail("INVALID_ARGUMENT", "Default source is outside the track")
		}
		manual := 0
		if request.SourceTrackID != nil {
			manual = 1
		}
		_, err = m.tx.ExecContext(ctx, "UPDATE music_sources SET single_manual_default=? WHERE owner=? AND track_id=? AND id=track_id", manual, owner, id)
	} else {
		if _, err = readRecording(ctx, m.tx, owner, id, true); err != nil {
			return m.result, err
		}
		if request.SourceTrackID == nil {
			_, err = m.tx.ExecContext(ctx, "DELETE FROM recording_default_sources WHERE owner=? AND recording_id=?", owner, id)
		} else {
			member, e := linkRecording(ctx, m.tx, owner, *request.SourceTrackID)
			if e != nil {
				return m.result, e
			}
			if member != id {
				return m.result, domain.Fail("INVALID_ARGUMENT", "Default source is outside the recording")
			}
			_, err = m.tx.ExecContext(ctx, `INSERT INTO recording_default_sources(owner,recording_id,source_id) VALUES(?,?,?)
 ON CONFLICT(owner,recording_id) DO UPDATE SET source_id=excluded.source_id`, owner, id, *request.SourceTrackID)
		}
		if err == nil {
			_, err = m.tx.ExecContext(ctx, "UPDATE recordings SET updated_at=? WHERE owner=? AND id=?", time.Now().UTC().Format(time.RFC3339Nano), owner, id)
		}
	}
	if err != nil {
		return m.result, err
	}
	m.result.RecordingID = &id
	m.result.Changes = append(m.result.Changes, matching.LinkChange{Operation: "defaultSource", SourceTrackID: request.SourceTrackID, FromRecordingID: &id, ToRecordingID: &id})
	return m.finish(ctx)
}
