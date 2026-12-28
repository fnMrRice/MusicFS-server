package sqlite_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/catalog"
	"github.com/fnMrRice/MusicFS-server/src/playback/onlinecache"
)

func TestCatalogSortKeysAndTies(t *testing.T) {
	s := libraryFixture(t, 4)
	ctx := t.Context()
	for _, row := range []struct {
		id, artist string
		duration   int
	}{
		{"track-00000", "beta", 20},
		{"track-00001", "Beta", 20},
		{"track-00002", "ALPHA", 10},
	} {
		if _, err := s.DB.ExecContext(ctx, `UPDATE tracks SET document=json_set(document,
			'$.artists',json_array(?, 'Guest'),'$.durationMs',?) WHERE id=?`, row.artist, row.duration, row.id); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		field, order string
		want         []string
	}{
		{"artist", "asc", []string{"track-00002", "track-00003", "track-00000", "track-00001"}},
		{"artist", "desc", []string{"track-00000", "track-00001", "track-00003", "track-00002"}},
		{"duration", "asc", []string{"track-00002", "track-00000", "track-00001", "track-00003"}},
		{"duration", "desc", []string{"track-00003", "track-00000", "track-00001", "track-00002"}},
		{"bitrate", "desc", []string{"track-00000", "track-00001", "track-00002", "track-00003"}},
	} {
		query := catalog.Query{Sort: tc.field, Order: tc.order, Q: "Guest FLAC"}
		page, err := s.CreateCatalogQuery(ctx, "admin", query, 10, "")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, raw := range page.Items {
			var track catalog.Track
			if err := json.Unmarshal(raw, &track); err != nil {
				t.Fatal(err)
			}
			got = append(got, track.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s: got %v, want %v", tc.field, tc.order, got, tc.want)
		}
	}
}

func TestExplicitSelectionOnlyDecodesRequestedTracks(t *testing.T) {
	s := libraryFixture(t, 4)
	ctx := t.Context()
	// 未选曲目的损坏元数据不能阻断选择；实际选中损坏条目时仍要报告错误。
	if _, err := s.DB.ExecContext(ctx, `UPDATE tracks SET document=json_set(document,'$.durationMs','bad') WHERE id='track-00001'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE tracks SET ignored=1 WHERE id='track-00002'"); err != nil {
		t.Fatal(err)
	}
	selection := library.TrackSelection{SourceTrackIDs: []string{"track-00003", "track-00000"}}
	got, err := s.ResolveTrackSelection(ctx, "admin", selection)
	if err != nil || got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != "track-00000" || got.Items[1].ID != "track-00003" {
		t.Fatalf("selection lost library order: %+v %v", got, err)
	}
	selection.SourceTrackIDs[0] = "track-00002"
	var detail *domain.Error
	if _, err := s.ResolveTrackSelection(ctx, "admin", selection); !errors.As(err, &detail) || detail.Code != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND for ignored source, got %v", err)
	}
	selection.SourceTrackIDs[0] = "track-00001"
	var badField *json.UnmarshalTypeError
	if _, err := s.ResolveTrackSelection(ctx, "admin", selection); !errors.As(err, &badField) {
		t.Fatalf("expected a decoding error for selected source, got %v", err)
	}
}

func TestCatalogProjectsCurrentDownloadsOnEveryPage(t *testing.T) {
	s := libraryFixture(t, 2)
	ctx := t.Context()
	record := onlinecache.Record{Owner: "admin", Plugin: "provider", Source: "track-00000", Key: "first", Version: onlinecache.Version{ID: "version-a"}}
	if err := s.SaveOnlineDownload(ctx, record); err != nil {
		t.Fatal(err)
	}
	check := func(page catalog.Page, id, version string) {
		t.Helper()
		var track catalog.Track
		if len(page.Items) != 1 {
			t.Fatalf("expected one track, got %d", len(page.Items))
		}
		if err := json.Unmarshal(page.Items[0], &track); err != nil {
			t.Fatal(err)
		}
		if track.ID != id || track.Downloaded != (version != "") ||
			version == "" && len(track.DownloadVersions) != 0 ||
			version != "" && (len(track.DownloadVersions) != 1 || track.DownloadVersions[0].ID != version) {
			t.Fatalf("unexpected download state: %+v", track)
		}
	}
	first, err := s.CreateCatalogQuery(ctx, "admin", catalog.Query{}, 1, "")
	if err != nil || first.NextCursor == nil {
		t.Fatalf("expected another page: %v", err)
	}
	check(first, "track-00000", "version-a")
	if err := s.ForgetOnlineDownload(ctx, onlinecache.DownloadTarget{Owner: "admin", SourceID: record.Source, VersionID: record.ID}); err != nil {
		t.Fatal(err)
	}
	record.Source, record.Key, record.ID = "track-00001", "second", "version-b"
	if err := s.SaveOnlineDownload(ctx, record); err != nil {
		t.Fatal(err)
	}
	next, err := s.CatalogQueryPage(ctx, "admin", first.QueryID, *first.NextCursor, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(next, "track-00001", "version-b")
	replay, err := s.CatalogQueryPage(ctx, "admin", first.QueryID, "", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(replay, "track-00000", "")
}
