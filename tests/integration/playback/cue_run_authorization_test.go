package playback_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/playback/processedcache"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
)

func runSegment(start, end int64) cuesheet.Segment {
	return cuesheet.Segment{StartFrames: start, EndFrames: new(end)}
}

func runDescriptionJSON(t *testing.T, d playback.Description) []byte {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCueRunCacheAuthorizesMergedInterval(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	f.request.SourceTrackID = f.tracks[1].ID
	ctx := t.Context()
	create := func(name string, first cuesheet.Segment, next ...cuesheet.Segment) playback.Description {
		t.Helper()
		f.request.Cue, f.request.CueNext = &first, next
		return f.create(t, "run-cache-"+name)
	}
	first := runSegment(75, 150)
	middle := runSegment(150, 225)
	run := create("run", first, middle, runSegment(225, 300))
	repartitioned := create("repartitioned", first, runSegment(150, 226), runSegment(226, 300))
	single := create("single", runSegment(75, 300))
	short := create("first-only", first)
	extended := create("extended", first, middle, runSegment(225, 301))
	open := create("open", first, middle, cuesheet.Segment{StartFrames: 225})
	// 构造总范围相同但中间缺一帧的会话，存储授权不能直接取首尾端点。
	gap := create("gap", first, runSegment(150, 300))
	gap.CueNext = []cuesheet.Segment{runSegment(151, 300)}
	if err := f.repo.PlaybackSave(ctx, gap.SessionID, runDescriptionJSON(t, gap), "active", gap.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	auth := func(d playback.Description) processedcache.Authorization {
		return processedcache.Authorization{SessionID: d.SessionID, AttemptID: d.AttemptID}
	}
	for _, tc := range []struct {
		name          string
		end           int64
		owner         playback.Description
		share, reject []playback.Description
	}{
		{"merged", 300, run, []playback.Description{repartitioned, single}, []playback.Description{short, extended, open, gap}},
		{"first-only", 150, short, nil, []playback.Description{run, extended, open, gap}},
		{"to-eof", -1, open, nil, []playback.Description{run, short, extended, gap}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record, owner := cacheRecord(f, tc.owner)
			record.Identity.Cue = processedcache.CueBounds{StartFrames: 75, EndFrames: tc.end}
			key, err := record.Identity.Key()
			if err != nil {
				t.Fatal(err)
			}
			record.Key = key
			for _, d := range tc.reject {
				recoveryError(t, f.repo.PublishProcessedCache(ctx, record, auth(d)), "CONFLICT")
			}
			if err := f.repo.PublishProcessedCache(ctx, record, owner); err != nil {
				t.Fatal(err)
			}
			for _, d := range append([]playback.Description{tc.owner}, tc.share...) {
				if err := f.repo.CheckProcessedCache(ctx, record, auth(d)); err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range tc.reject {
				recoveryError(t, f.repo.CheckProcessedCache(ctx, record, auth(d)), "CONFLICT")
			}
		})
	}
}

func TestCueRunRecoveryCommitProtectsTrackBoundaries(t *testing.T) {
	f := recoverySetup(t, nil, 0)
	f.request.SourceTrackID = f.tracks[0].ID
	f.request.Cue = new(runSegment(75, 150))
	original := []cuesheet.Segment{runSegment(150, 225), runSegment(225, 300)}
	moved := []cuesheet.Segment{runSegment(150, 226), runSegment(226, 300)}
	inserted := []cuesheet.Segment{runSegment(150, 200), runSegment(200, 225), runSegment(225, 300)}
	joined := []cuesheet.Segment{runSegment(150, 300)}
	gap := []cuesheet.Segment{runSegment(150, 225), runSegment(226, 300)}
	for _, tc := range []struct {
		name                  string
		before, after, replay []cuesheet.Segment
		allow                 bool
	}{
		{"unchanged", original, original, original, true},
		{"moved-divider", original, moved, moved, false},
		{"inserted-track", original, inserted, inserted, false},
		{"joined-tracks", original, joined, joined, false},
		{"dropped-tail", original, nil, nil, false},
		{"extended-single", nil, original, original, false},
		{"forged-replay", original, original, moved, false},
		{"invalid-stored-gap", gap, gap, gap, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f.request.CueNext = tc.before
			if tc.name == "invalid-stored-gap" {
				f.request.CueNext = original
			}
			d := f.create(t, "run-create-"+tc.name)
			if tc.name == "invalid-stored-gap" {
				// 绕过创建请求的连续性校验，模拟损坏的存储记录。
				d.CueNext = tc.before
				if err := f.repo.PlaybackSave(ctx, d.SessionID, runDescriptionJSON(t, d), "active", d.ExpiresAt); err != nil {
					t.Fatal(err)
				}
			}
			before := runDescriptionJSON(t, d)
			previous := d.AttemptID
			d.AttemptID, d.RepresentationID = domain.NewID(), domain.NewID()
			d.StreamURL = "/api/v1/playback/sessions/" + d.SessionID + "/attempts/" + d.AttemptID + "/stream"
			// 从第二首内部继续；单曲对照使用双方都能播放的位置，避免越界先触发拒绝。
			d.PositionOriginMs = 1500
			if len(tc.before) == 0 || len(tc.after) == 0 {
				d.PositionOriginMs = 500
			}
			d.CueNext = tc.after
			next := runDescriptionJSON(t, d)
			d.CueNext = tc.replay
			result := runDescriptionJSON(t, d)
			from := timelineTarget(f.tracks[0])
			commit := timeline.Commit{
				SessionID: d.SessionID, Owner: domain.LibraryScope, PreviousAttemptID: previous,
				Check:    timeline.Check{From: from, To: from, PositionMs: d.PositionOriginMs},
				Continue: true, Description: next, Result: result, ExpiresAt: d.ExpiresAt,
				Route: "playback/" + d.SessionID + "/recover", Key: "run-recovery-" + tc.name, Digest: "run-recovery-digest",
			}
			err := f.repo.CommitRecovery(ctx, commit)
			wantSession, wantResult := before, []byte(nil)
			if tc.allow {
				if err != nil {
					t.Fatal(err)
				}
				wantSession, wantResult = next, result
			} else {
				recoveryError(t, err, "CONFLICT")
			}
			var stored []byte
			if err := f.repo.DB.QueryRowContext(ctx, "SELECT description FROM playback_sessions WHERE id=? AND state='active'", d.SessionID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			saved, err := f.repo.Result(ctx, commit.Owner, commit.Route, commit.Key, commit.Digest)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stored, wantSession) || !bytes.Equal(saved, wantResult) {
				t.Fatal("recovery stored unexpected session or replay boundaries")
			}
		})
	}
}
