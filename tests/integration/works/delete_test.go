package works_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

func TestDeletedWorksRemainInDatabaseUntilCleanup(t *testing.T) {
	store, _ := workStore(t)
	ctx := t.Context()
	keep := createWork(t, store, "alice", sampleRequest())
	for _, kind := range []string{"cd_album", "asmr", "radio"} {
		work := createWork(t, store, "alice", works.CreateRequest{ContentType: kind, Title: kind, Tags: []string{"tag"}})
		if err := store.DeleteWork(ctx, "alice", work.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteWork(ctx, "alice", work.ID); err != nil {
			t.Fatalf("repeat delete for %s: %v", kind, err)
		}
		_, err := store.Work(ctx, "alice", work.ID)
		requireCode(t, err, "NOT_FOUND")
	}
	items, err := store.Works(ctx, "alice", works.Query{Limit: 10})
	if err != nil || len(items) != 1 || items[0].ID != keep.ID {
		t.Fatalf("visible works after delete: %+v, %v", items, err)
	}
	marked := func(want int) {
		t.Helper()
		var count int
		err := store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM works WHERE owner=? AND deleted=1", "alice").Scan(&count)
		if err != nil || count != want {
			t.Fatalf("marked works: got %d, want %d, error %v", count, want, err)
		}
	}
	marked(3)
	for _, want := range []int64{3, 0} {
		count, err := store.PurgeDeletedWorks(ctx, "alice")
		if err != nil || count != want {
			t.Fatalf("cleanup: got %d, want %d, error %v", count, want, err)
		}
	}
	marked(0)
	if _, err := store.Work(ctx, "alice", keep.ID); err != nil {
		t.Fatalf("cleanup removed active work: %v", err)
	}
}
