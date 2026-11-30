package storage_test

import (
	"database/sql"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
)

func seedSingleLibraryUpgrade(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, statement := range []string{
		`INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
		  SELECT provider,'admin',provider,'shared-id','root','track.flac','v1','asset-'||provider,'audio/flac',12,
		         json_object('sourceTrackId',provider,'assetId','asset-'||provider,'providerInstanceId',provider,'title',provider,'artists',json_array(),'availability','available')
		  FROM (SELECT 'source-a' AS provider UNION ALL SELECT 'source-b')`,
		`INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,forced_source_id,position,created_at,updated_at)
		  SELECT owner,'favorites','',id,id,id,0,'2023-01-01T00:00:00Z','2023-01-01T00:00:00Z' FROM tracks`,
		`INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,forced_source_id,position,created_at,updated_at)
		  SELECT owner,'recently-played','',id,id,id,0,strftime('%Y-%m-%dT%H:%M:%fZ','now'),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM tracks`,
		`INSERT INTO plugin_settings(owner,plugin_id,revision,document) VALUES
		  ('existing-user','source-a',5,'{"language":"zh"}'),('admin','source-b',2,'{"language":"en"}'),
		  ('existing-user','source-b',7,'{"language":"zh"}'),('admin','musicfs.dsp.pipeline',1,'{}'),
		  ('__musicfs_system__','musicfs.dsp.global',1,'{}')`,
		`INSERT INTO recommendation_pages(owner_id,scope,server_day,successful,sources_json)
		  VALUES('existing-user','account-and-source','2023-01-01',1,'[]')`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
}

func assertSingleLibraryUpgrade(t *testing.T, store *sqlite.Store) {
	t.Helper()
	for _, id := range []string{"source-a", "source-b"} {
		if track, err := store.FindTrack(t.Context(), domain.LibraryScope, id); err != nil || track.ID != id {
			t.Fatalf("source %s changed after upgrade: %+v %v", id, track, err)
		}
	}
	for _, kind := range []string{personal.Favorites, personal.Recent} {
		page, err := store.PersonalCollection(t.Context(), domain.LibraryScope, kind, "", 10)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("missing %s after upgrade: %+v %v", kind, page, err)
		}
	}
	for id, language := range map[string]string{"source-a": "zh", "source-b": "en"} {
		record, err := store.GetPluginSettings(t.Context(), domain.LibraryScope, id)
		if err != nil || record.Values["language"] != language {
			t.Fatalf("unexpected preference for %s: %+v %v", id, record, err)
		}
	}
	page, err := store.ReadRecommendationPage(t.Context(), "account-and-source", 0)
	if err != nil || page.Day != "2023-01-01" {
		t.Fatal("missing recommendation history", page, err)
	}
	var count int
	if err := store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM plugin_settings WHERE plugin_id IN ('musicfs.dsp.pipeline','musicfs.dsp.global')").Scan(&count); err != nil || count != 0 {
		t.Fatal("stored server effects survived the upgrade", count, err)
	}
}
