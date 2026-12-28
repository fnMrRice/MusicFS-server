package sqlite

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/library/music"
)

func TestMusicTrackTitlePages(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "titles.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	// 标题仅大小写不同或完全相同时，分页必须按 ID 跨过并列项。
	var tied []string
	var last string
	for i, title := range []string{"album", "Ballad", "Album", "album"} {
		input := music.TrackInput{TrackFields: music.TrackFields{Title: title}}
		item, err := store.SaveMusicTrack(ctx, "admin", "", 0, input, fmt.Sprintf("title-page-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if title == "Ballad" {
			last = item.ID
		} else {
			tied = append(tied, item.ID)
		}
	}
	slices.Sort(tied)
	q := music.Query{Limit: 1}
	for n, id := range append(tied, last) {
		page, err := store.MusicTracks(ctx, "admin", q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != id || (page.NextAfter != nil) != (n < len(tied)) {
			t.Fatalf("unexpected page %d: %+v", n, page)
		}
		if page.NextAfter != nil {
			q.After = *page.NextAfter
		}
	}

	for _, after := range []string{"", tied[0]} {
		query, args, _ := musicTrackPageQuery("admin", music.Query{Limit: 16}, after)
		rows, err := store.DB.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var node, parent, unused int
			var step string
			if err := rows.Scan(&node, &parent, &unused, &step); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			plan = append(plan, step)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "music_tracks_title") || strings.Contains(joined, "TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("expected index-ordered title page, got:\n%s", joined)
		}
	}
}
