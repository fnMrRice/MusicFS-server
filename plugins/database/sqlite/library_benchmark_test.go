package sqlite_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/catalog"
)

// 使用真实迁移和曲目触发器。只生成元数据，建库、造数与移除已测快照都在计时区间外。
func libraryFixture(tb testing.TB, size int) *sqlite.Store {
	tb.Helper()
	ctx := tb.Context()
	s, err := sqlite.Open(ctx, filepath.Join(tb.TempDir(), "library.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := s.Close(); err != nil {
			tb.Error(err)
		}
	})
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		tb.Fatal(err)
	}
	defer tx.Rollback()
	insert, err := tx.PrepareContext(ctx, `INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
		VALUES(?,'admin','local',?,'music',?,'v1',?,'audio/flac',1024,?)`)
	if err != nil {
		tb.Fatal(err)
	}
	defer insert.Close()
	genre, format := "Pop", "flac"
	for i := range size {
		id := fmt.Sprintf("track-%05d", i)
		track := library.Track{
			ID: id, ProviderID: "local", DisplayName: id + ".flac",
			Artists: []string{fmt.Sprintf("Artist %03d", i%100), "Guest"},
			Genre:   &genre, Container: &format, AssetID: "asset-" + id, Availability: "available",
		}
		raw, err := json.Marshal(track)
		if err != nil {
			tb.Fatal(err)
		}
		path := fmt.Sprintf("disc-%04d/%s", i/10, track.DisplayName)
		if _, err := insert.ExecContext(ctx, id, id, path, track.AssetID, raw); err != nil {
			tb.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
	return s
}

func BenchmarkLibraryQueries(b *testing.B) {
	for _, size := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("tracks=%d", size), func(b *testing.B) {
			s := libraryFixture(b, size)
			b.Run("SelectTwo", func(b *testing.B) {
				last := fmt.Sprintf("track-%05d", size-1)
				selection := library.TrackSelection{SourceTrackIDs: []string{last, "track-00000"}}
				b.ReportAllocs()
				for b.Loop() {
					got, err := s.ResolveTrackSelection(b.Context(), "admin", selection)
					if err != nil || got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != "track-00000" || got.Items[1].ID != last {
						b.Fatalf("unexpected selection: total=%d err=%v", got.Total, err)
					}
				}
			})
			b.Run("Facets", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					got, err := s.CatalogFacets(b.Context(), "admin", "")
					if err != nil || len(got.Formats) != 1 || got.Formats[0].TrackCount != size || len(got.Directories) != size/10+1 {
						b.Fatalf("unexpected facets: formats=%v directories=%d err=%v", got.Formats, len(got.Directories), err)
					}
				}
			})
			b.Run("ArtistSortFirstPage", func(b *testing.B) {
				query := catalog.Query{Type: "tracks", Sort: "artist"}
				b.ReportAllocs()
				for b.Loop() {
					page, err := s.CreateCatalogQuery(b.Context(), "admin", query, 50, "")
					if err != nil || page.Total != size || len(page.Items) != 50 || page.NextCursor == nil {
						b.Fatalf("unexpected first page: total=%d err=%v", page.Total, err)
					}
					b.StopTimer()
					if _, err := s.DB.ExecContext(b.Context(), "DELETE FROM catalog_queries WHERE id=?", page.QueryID); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
			})
		})
	}
}
