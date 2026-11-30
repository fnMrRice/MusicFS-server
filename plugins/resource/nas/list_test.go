package nas

import (
	"context"
	"maps"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

// 同一组断言覆盖两个实际协议读取根。分页顺序由服务器返回，以原始条目数推进。
func checkNASListing(t *testing.T, ctx context.Context, root resource.Root) {
	t.Helper()
	for _, kind := range []string{"all", "directory", "file"} {
		t.Run("list_"+kind, func(t *testing.T) {
			want := map[string]int64{}
			if kind != "directory" {
				want["notes.txt"], want["empty.bin"] = 11, 0
			}
			if kind != "file" {
				want["covers"] = -1
			}
			found := map[string]int64{}
			pages := 0
			for offset := 0; ; {
				page, err := resource.List(ctx, root, "files", kind, offset, 1)
				if err != nil {
					t.Fatal(err)
				}
				pages++
				if len(page.Entries) > 1 {
					t.Fatalf("page exceeded limit: %+v", page)
				}
				for _, entry := range page.Entries {
					if _, duplicate := found[entry.Name]; duplicate {
						t.Fatalf("duplicate entry: %q", entry.Name)
					}
					switch entry.Kind {
					case "directory":
						if entry.SizeBytes != nil {
							t.Fatalf("unexpected directory size: %+v", entry)
						}
						found[entry.Name] = -1
					case "file":
						if entry.SizeBytes == nil || *entry.SizeBytes < 0 {
							t.Fatalf("invalid file size: %+v", entry)
						}
						found[entry.Name] = *entry.SizeBytes
					default:
						t.Fatalf("unexpected entry kind: %q", entry.Kind)
					}
				}
				if page.NextOffset == nil {
					break
				}
				if *page.NextOffset != offset+1 || *page.NextOffset > 3 {
					t.Fatalf("invalid next offset: %d from %d", *page.NextOffset, offset)
				}
				offset = *page.NextOffset
			}
			if pages < 3 || !maps.Equal(found, want) {
				t.Fatalf("unexpected listing: %v across %d pages, want %v", found, pages, want)
			}
		})
	}
}
