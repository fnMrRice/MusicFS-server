package storage_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func deferredPlaylistAddition(t *testing.T) (*sqlite.Store, playlists.Binding, string) {
	t.Helper()
	s, ctx := catalogStore(t), t.Context()
	remote := playlistMatchOnline()
	remote.Composers = nil
	for _, id := range []string{"427", "428"} {
		remote.ExternalID = id
		catalogPublish(t, s, remote)
	}
	local := publishEvidenceTracks(t, s, playlistMatchLocal())[0]
	p := playlistCreate(t, s, "admin", "Local playlist")
	b := remoteBinding()
	b.AccountID = "account"
	if _, err := s.LinkPlaylist(ctx, "admin", b, p.ID); err != nil {
		t.Fatal(err)
	}
	_, err := s.EditPlaylist(ctx, "admin", p.ID, playlists.EditPlaylistRequest{
		ExpectedRevision: p.RuleRevision, Name: p.Name, Bindings: []playlists.PlaylistBinding{localBinding(local.ID)},
	}, "append-for-verification")
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.NextPlaylistAddition(ctx)
	if err != nil || next == nil || next.Match == nil || len(next.Match.TrackIDs) != 2 ||
		!slices.Contains(next.Match.TrackIDs, "427") || !slices.Contains(next.Match.TrackIDs, "428") {
		t.Fatalf("expected both candidate tracks for verification: %+v %v", next, err)
	}
	return s, b, p.ID
}

func TestPlaylistLinkVerifiesMissingComposerBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		name       string
		firstError string
		second     []string
		wantWrite  bool
		wantRetry  bool
	}{
		{name: "temporary failure followed by match", firstError: "RATE_LIMITED", second: []string{"H. Wu", "m. chen"}, wantWrite: true},
		{name: "two nonmatching candidates", second: []string{"Local singer"}},
		{name: "missing candidate and no credited composer", firstError: "NOT_FOUND"},
		{name: "temporary failure with no other match", firstError: "RATE_LIMITED", wantRetry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, b, _ := deferredPlaylistAddition(t)
			var lookups []string
			writer := playlistWriter{binding: b, sent: make(chan string, 2)}
			writer.composers = func(ctx context.Context, track string) ([]string, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("candidate lookup has no deadline")
				}
				lookups = append(lookups, track)
				if len(lookups) == 1 {
					if tc.firstError != "" {
						return nil, domain.Fail(tc.firstError, "Lookup failed")
					}
					return []string{"Other composer"}, nil
				}
				return tc.second, nil
			}
			stop := playlists.NewLinks(s, writer).Start(t.Context())
			defer stop()
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, err := s.PlaylistLinks(t.Context(), "admin")
				if err != nil || len(status) != 1 {
					t.Fatalf("missing linked playlist: %+v %v", status, err)
				}
				if !tc.wantRetry && status[0].PendingCount == 0 ||
					tc.wantRetry && status[0].PendingCount == 1 && status[0].LastErrorCode == tc.firstError {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("unexpected delivery status: %+v", status)
				}
				time.Sleep(5 * time.Millisecond)
			}
			stop()
			if len(lookups) != 2 || lookups[0] == lookups[1] {
				t.Fatalf("unexpected inspected candidates: %v", lookups)
			}
			if tc.wantWrite {
				select {
				case sent := <-writer.sent:
					if sent != lookups[1] {
						t.Fatalf("wrote %q but only %q matched", sent, lookups[1])
					}
				default:
					t.Fatal("matching candidate was never sent")
				}
			}
			if len(writer.sent) != 0 {
				t.Fatal("unverified or duplicate candidate was sent")
			}
		})
	}
}

func TestPlaylistUnlinkCancelsComposerVerification(t *testing.T) {
	s, b, playlistID := deferredPlaylistAddition(t)
	started := make(chan struct{})
	writer := playlistWriter{binding: b, sent: make(chan string, 1)}
	writer.composers = func(ctx context.Context, _ string) ([]string, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	service := playlists.NewLinks(s, writer)
	stop := service.Start(t.Context())
	defer stop()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("composer verification did not start")
	}
	if err := service.Unlink(t.Context(), "admin", b.RemoteRef, playlistID); err != nil {
		t.Fatal(err)
	}
	stop()
	expectPlaylistAddition(t, s, b.RemoteRef, "")
	if len(writer.sent) != 0 {
		t.Fatal("unlink sent an unverified track")
	}
}

func TestPlaylistLinkConfirmedVersionKeepsAdditionOrder(t *testing.T) {
	s, b, playlistID := deferredPlaylistAddition(t)
	ctx := t.Context()
	first, err := s.NextPlaylistAddition(ctx)
	if err != nil || first == nil || first.Match == nil {
		t.Fatal(first, err)
	}
	p, err := s.Playlist(ctx, "admin", playlistID)
	if err != nil {
		t.Fatal(err)
	}
	// 核实期间又直接加入了另一首歌和同一个候选，两者按首次添加次序投递。
	var ids []string
	for _, id := range []string{"900", "428"} {
		track := playlistMatchOnline()
		track.ExternalID = id
		ids = append(ids, catalogPublish(t, s, track).ID)
	}
	if _, err = s.EditPlaylist(ctx, "admin", playlistID, playlists.EditPlaylistRequest{
		ExpectedRevision: p.RuleRevision, Name: p.Name, Bindings: append(p.Bindings, localBinding(ids...)),
	}, "append-while-verifying"); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolvePlaylistAddition(ctx, first.ID, "428"); err != nil {
		t.Fatal(err)
	}
	confirmed, err := s.NextPlaylistAddition(ctx)
	if err != nil || confirmed == nil || confirmed.ID != first.ID || confirmed.TrackID != "428" || confirmed.Match != nil {
		t.Fatalf("confirmed addition moved in the queue: %+v %v", confirmed, err)
	}
	if err = s.FinishPlaylistAddition(ctx, confirmed.ID, "", 0); err != nil {
		t.Fatal(err)
	}
	expectPlaylistAddition(t, s, b.RemoteRef, "900")
}

type interruptedComposerWrite struct{ playlistWriter }

func (w interruptedComposerWrite) AddPlaylistTrack(ctx context.Context, _ string, _ playlists.RemoteRef, id string, _ bool) (int64, error) {
	w.sent <- id
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestPlaylistLinkKeepsConfirmedIDAfterInterruptedWrite(t *testing.T) {
	s, b, _ := deferredPlaylistAddition(t)
	writer := playlistWriter{binding: b, sent: make(chan string, 1)}
	writer.composers = func(context.Context, string) ([]string, error) { return []string{"M. Chen"}, nil }
	stop := playlists.NewLinks(s, interruptedComposerWrite{writer}).Start(t.Context())
	defer stop()
	var sent string
	select {
	case sent = <-writer.sent:
	case <-time.After(5 * time.Second):
		t.Fatal("confirmed candidate was never sent")
	}
	stop()
	next, err := s.NextPlaylistAddition(t.Context())
	if err != nil || next == nil || next.Match != nil || next.TrackID != sent {
		t.Fatalf("interrupted write lost its confirmed platform identity %q: %+v %v", sent, next, err)
	}
}
