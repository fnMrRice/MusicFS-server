package resource_test

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

func TestMixedAndFilteredPages(t *testing.T) {
	root := fstest.MapFS{"albums/one.wav": {Data: []byte("one")}, "cover.jpg": {Data: []byte("image")}, "notes.txt": {Data: []byte("text")}}
	for kind, count := range map[string]int{"all": 3, "directory": 1, "file": 2} {
		var entries []resource.Entry
		offset := 0
		for {
			page, err := resource.List(context.Background(), root, ".", kind, offset, 1)
			if err != nil {
				t.Fatal(err)
			}
			entries = append(entries, page.Entries...)
			if page.NextOffset == nil {
				break
			}
			if *page.NextOffset <= offset {
				t.Fatal("cursor did not advance")
			}
			offset = *page.NextOffset
		}
		if len(entries) != count {
			t.Fatalf("%s returned %v", kind, entries)
		}
		for _, entry := range entries {
			if (entry.Kind == "file") != (entry.SizeBytes != nil) || kind != "all" && entry.Kind != kind {
				t.Fatalf("unexpected entry: %+v", entry)
			}
			if entry.Name == "notes.txt" && *entry.SizeBytes != 4 {
				t.Fatal("incorrect byte length")
			}
		}
	}
}
