package catalogload_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
)

// 相邻两次写入指向同一首，既有首次收藏，又有并发重放。先从公开曲目接口获取编号。
func (w *workload) favoriteWrites(t *testing.T, total int) (func(int) error, func()) {
	t.Helper()
	ctx := t.Context()
	want := min((total+1)/2, *tracks, personal.MaxFavorites)
	ids := make([]string, 0, want)
	query := "?limit=100"
	for len(ids) < want {
		data, err := w.get(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		var result music.TrackPage
		if err = json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		for _, track := range result.Items {
			if track.ID == "" || track.Title != trackTitle(len(ids)) {
				t.Fatalf("unexpected favorite candidate at offset %d", len(ids))
			}
			ids = append(ids, track.ID)
			if len(ids) == want {
				break
			}
		}
		if len(ids) < want {
			if result.NextAfter == nil || len(result.Items) == 0 {
				t.Fatalf("only %d of %d favorite candidates found", len(ids), want)
			}
			query = "?limit=100&after=" + url.QueryEscape(*result.NextAfter)
		}
	}

	// 每个请求只写自己的时间戳，全部结束后再按曲目核对。
	stamps := make([]time.Time, total)
	write := func(i int) error {
		id := ids[(i/2)%len(ids)]
		data, err := w.request(ctx, http.MethodPut, "favorites/"+url.PathEscape(id))
		if err != nil {
			return err
		}
		var entry personal.Entry
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		if entry.MusicTrack.ID != id || entry.RecordedAt.IsZero() {
			return fmt.Errorf("unexpected favorite acknowledgement for write %d", i)
		}
		stamps[i] = entry.RecordedAt
		return nil
	}
	verify := func() {
		expected := make(map[string]time.Time, len(ids))
		for i, stamp := range stamps {
			id := ids[(i/2)%len(ids)]
			if first, ok := expected[id]; ok && !first.Equal(stamp) {
				t.Fatalf("favorite timestamp changed on replay at write %d", i)
			}
			expected[id] = stamp
		}
		if len(expected) != want {
			t.Fatalf("expected %d unique favorite IDs, got %d", want, len(expected))
		}
		w.verifyFavorites(t, expected)
		t.Logf("favorite_writes=%d unique=%d replays=%d", total, want, total-want)
	}
	return write, verify
}

func (w *workload) verifyFavorites(t *testing.T, expected map[string]time.Time) {
	t.Helper()
	const first = "favorites?limit=100"
	path := first
	for {
		data, err := w.request(t.Context(), http.MethodGet, path)
		if err != nil {
			t.Fatal(err)
		}
		var result personal.Page
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		for _, item := range result.Items {
			id := item.MusicTrack.ID
			if stamp, ok := expected[id]; !ok || !stamp.Equal(item.RecordedAt) {
				t.Fatalf("unexpected, duplicate or changed favorite %q", id)
			}
			delete(expected, id)
		}
		if result.NextCursor == nil {
			break
		}
		if len(result.Items) == 0 || len(expected) == 0 {
			t.Fatal("unexpected favorite continuation")
		}
		path = first + "&cursor=" + url.QueryEscape(*result.NextCursor)
	}
	if len(expected) != 0 {
		t.Fatalf("%d favorites missing after concurrent writes", len(expected))
	}
}
