package playback_test

import (
	"context"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

func TestPlaybackRetainsSourceReadUntilSessionStops(t *testing.T) {
	for _, end := range []string{"stop", "close"} {
		t.Run(end, func(t *testing.T) {
			service, repo, request, _ := playbackService(t)
			d, err := service.Create(context.Background(), request, "retained-source")
			if err != nil {
				t.Fatal(err)
			}
			// Create has completed and revoked its preparation task. The immutable
			// cached representation must still retain its independent session read.
			if _, err = repo.library.TryExclusive(context.Background(), "admin", "root", domain.NewID()); err == nil {
				t.Fatal("cached playback did not defer writeback")
			}
			switch end {
			case "stop":
				if err = service.Stop(context.Background(), d.SessionID); err != nil {
					t.Fatal(err)
				}
			case "close":
				service.Close()

			}
			lease, err := repo.library.TryExclusive(context.Background(), "admin", "root", domain.NewID())
			if err != nil {
				t.Fatal("stopped session retained read", err)
			}
			lease.Close()
		})
	}
}

func TestFailedPlaybackDoesNotLeakSourceLease(t *testing.T) {
	service, repo, request, _ := playbackService(t)
	request.Capabilities.Formats = nil
	if _, err := service.Create(context.Background(), request, "failed-source"); err == nil {
		t.Fatal("unsupported playback succeeded")
	}
	lease, err := repo.library.TryExclusive(context.Background(), "admin", "root", domain.NewID())
	if err != nil {
		t.Fatal("failed create leaked read", err)
	}
	lease.Close()
}
