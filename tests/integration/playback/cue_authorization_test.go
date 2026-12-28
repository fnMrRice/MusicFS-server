package playback_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback/processedcache"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
)

func TestCueCacheAuthorizationMatchesSessionBounds(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	f.request.SourceTrackID = f.tracks[1].ID
	// 所有会话使用同一资产和相同播放进度，只有分轨范围不同。
	cases := []struct {
		name    string
		segment *cuesheet.Segment
		bounds  processedcache.CueBounds
	}{
		{"whole", nil, processedcache.CueBounds{}},
		{"zero-to-eof", &cuesheet.Segment{}, processedcache.CueBounds{EndFrames: -1}},
		{"open", &cuesheet.Segment{StartFrames: 75}, processedcache.CueBounds{StartFrames: 75, EndFrames: -1}},
		{"bounded", &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(300))}, processedcache.CueBounds{StartFrames: 75, EndFrames: 300}},
		{"moved-start", &cuesheet.Segment{StartFrames: 76, EndFrames: new(int64(300))}, processedcache.CueBounds{StartFrames: 76, EndFrames: 300}},
		{"moved-end", &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(301))}, processedcache.CueBounds{StartFrames: 75, EndFrames: 301}},
	}
	records := make([]processedcache.Record, len(cases))
	auth := make([]processedcache.Authorization, len(cases))
	for i, tc := range cases {
		f.request.Cue = tc.segment
		d := f.create(t, "cue-cache-"+tc.name)
		r, a := cacheRecord(f, d)
		r.Identity.Cue = tc.bounds
		key, err := r.Identity.Key()
		if err != nil {
			t.Fatal(err)
		}
		r.Key = key
		records[i], auth[i] = r, a
	}
	for i, r := range records {
		t.Run(cases[i].name, func(t *testing.T) {
			ctx := t.Context()
			// 发布前先尝试错误会话，排除数据库唯一键冲突造成的假阳性。
			for j, a := range auth {
				if i != j {
					recoveryError(t, f.repo.PublishProcessedCache(ctx, r, a), "CONFLICT")
				}
			}
			if err := f.repo.PublishProcessedCache(ctx, r, auth[i]); err != nil {
				t.Fatal(err)
			}
			// 已发布的同一条缓存也必须逐次核验读取会话的分轨边界。
			for j, a := range auth {
				err := f.repo.CheckProcessedCache(ctx, r, a)
				if i != j {
					recoveryError(t, err, "CONFLICT")
				} else if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestCueRecoveryCommitPreservesSessionBounds(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	f.request.SourceTrackID = f.tracks[0].ID
	f.request.Cue = &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(300))}
	e := f.evidence(t, 1)
	ctx := t.Context()
	same := timeline.Check{From: e.From, To: e.From, PositionMs: 500}
	cross := timeline.Check{From: e.From, To: e.To, PositionMs: 500, EvidenceID: e.ID, Profile: e.Profile}
	// 先确认整轨对齐证据有效，隔离分轨跨源恢复的拒绝条件。
	if _, err := f.repo.CheckTimeline(ctx, domain.LibraryScope, cross); err != nil {
		t.Fatal(err)
	}
	stored := func(t *testing.T, sessionID string) []byte {
		t.Helper()
		var raw []byte
		if err := f.repo.DB.QueryRowContext(ctx, "SELECT description FROM playback_sessions WHERE id=? AND state='active'", sessionID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, tc := range []struct {
		name  string
		cue   *cuesheet.Segment
		check timeline.Check
		allow bool
	}{
		{"removed", nil, same, false},
		{"moved-start", &cuesheet.Segment{StartFrames: 76, EndFrames: new(int64(300))}, same, false},
		{"moved-end", &cuesheet.Segment{StartFrames: 75, EndFrames: new(int64(301))}, same, false},
		{"unbounded", &cuesheet.Segment{StartFrames: 75}, same, false},
		{"cross-source", f.request.Cue.Clone(), cross, false},
		{"unchanged", f.request.Cue.Clone(), same, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := f.create(t, "cue-recovery-create-"+tc.name)
			original := stored(t, d.SessionID)
			next := d
			next.Cue = tc.cue
			next.AttemptID, next.RepresentationID = domain.NewID(), domain.NewID()
			next.StreamURL = "/api/v1/playback/sessions/" + d.SessionID + "/attempts/" + next.AttemptID + "/stream"
			next.PositionOriginMs = tc.check.PositionMs
			route := "playback/" + d.SessionID + "/recover"
			if tc.check.From != tc.check.To {
				route += "-source"
				next.SourceTrackID, next.AssetID = e.To.SourceTrackID, e.To.AssetID
				next.PositionOriginMs += e.OffsetMs
			}
			raw, err := json.Marshal(next)
			if err != nil {
				t.Fatal(err)
			}
			commit := timeline.Commit{SessionID: d.SessionID, Owner: domain.LibraryScope, PreviousAttemptID: d.AttemptID,
				Check: tc.check, Continue: true, Description: raw, Result: raw, ExpiresAt: d.ExpiresAt,
				Route: route, Key: "cue-recovery-" + tc.name, Digest: "cue-recovery-digest"}
			err = f.repo.CommitRecovery(ctx, commit)
			if tc.allow {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				recoveryError(t, err, "CONFLICT")
			}
			result, err := f.repo.Result(ctx, commit.Owner, commit.Route, commit.Key, commit.Digest)
			if err != nil {
				t.Fatal(err)
			}
			if tc.allow {
				if !bytes.Equal(stored(t, d.SessionID), raw) || !bytes.Equal(result, raw) {
					t.Fatal("valid recovery did not persist the new attempt and idempotency result")
				}
			} else if !bytes.Equal(stored(t, d.SessionID), original) || len(result) != 0 {
				t.Fatal("rejected recovery changed the active session or stored an idempotency result")
			}
		})
	}
}
