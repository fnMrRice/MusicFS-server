package storage_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/migrationfiles"
	"github.com/fnMrRice/MusicFS-server/plugins/database/postgres/schema"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/migrations"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/metadata/identification"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestPlaylistTracksMigrationRetainsOnlineMembership(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "v58.sqlite")
		db := openMigrationFixture(t, path)
		execMigrationSQL(t, db, "CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY)")
		steps, err := migrations.Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			if step.Version > 58 {
				break
			}
			execMigrationSQL(t, db, step.SQL)
		}
		execMigrationSQL(t, db, "INSERT INTO schema_migrations VALUES(58)")
		seedLegacyPlaylist(t, db)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		s, err := sqlite.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		checkMigratedPlaylist(t, s.DB)
		snapshot, err := s.RebuildPlaylist(t.Context(), "library", "combined", playlists.RebuildRequest{ExpectedRuleRevision: 1}, "rebuild-migrated-playlist")
		if err != nil {
			t.Fatal(err)
		}
		hidden := map[string]bool{}
		for _, row := range snapshot.Entries {
			if row.Source.TrackID == nil {
				t.Fatal("Rebuilt member has no catalog track", row)
			}
			for _, contribution := range row.Provenance {
				hidden[contribution.EntryID] = contribution.Hidden
				if contribution.EntryID == "original" && contribution.Source.Key() != "remote:r2" {
					t.Fatal("Platform provenance changed", contribution)
				}
			}
		}
		if !reflect.DeepEqual(hidden, map[string]bool{"one": true, "two": true, "three": false, "four": false, "original": true}) {
			t.Fatalf("Unexpected visibility after rebuilding nested playlist: %v", hidden)
		}
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		db := testkit.PostgresDatabase(t, testkit.PostgresOptions(t))
		applyPostgresThrough(t, db, 9)
		execMigrationSQL(t, db, "CREATE TABLE postgres_schema_migrations(version BIGINT PRIMARY KEY); INSERT INTO postgres_schema_migrations VALUES(9)")
		seedLegacyPlaylist(t, db)
		if err := schema.Migrate(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		checkMigratedPlaylist(t, db)
	})
}

// 按原始版本还原 PostgreSQL 夹具，包括已归入批次的旧 SQL。
func applyPostgresThrough(t *testing.T, db *sql.DB, version int) {
	t.Helper()
	dir := filepath.Join(testkit.RepositoryRoot(), "plugins", "database", "postgres", "schema")
	steps, err := migrationfiles.LoadFrom(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps[:version] {
		execMigrationSQL(t, db, step.SQL)
	}
}

func execMigrationSQL(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), statement); err != nil {
		t.Fatalf("migration fixture: %v", err)
	}
}

func seedLegacyPlaylist(t *testing.T, db *sql.DB) {
	t.Helper()
	execMigrationSQL(t, db, `INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
 VALUES('file','library','provider','100','online-audio','','unversioned','original-asset','',0,'{"title":"Existing"}');
 INSERT INTO recordings VALUES('recording','library','2020','2020');
 INSERT INTO recording_source_links VALUES('library','file','recording','manual',1);
 INSERT INTO remote_sources VALUES
 ('r1','library','provider','account','100','{"remoteSourceId":"r1"}'),
 ('r2','library','provider','account','200','{"remoteSourceId":"r2"}'),
 ('r3','library','provider','second-account','200','{"remoteSourceId":"r3"}'),
 ('r4','library','provider','account','400','{"remoteSourceId":"r4"}'),
 ('r5','library','provider','other-account','200','{"remoteSourceId":"r5","_playlistMatch":{"title":"Selected","composers":["Composer"],"album":"Original album"}}');
 INSERT INTO personal_playlists VALUES
 ('local','library',2,1,0,'{"playlistId":"local","bindings":[{"bindingId":"b","kind":"local","entries":[
 {"entryId":"one","source":{"remoteSourceId":"r1"}},{"entryId":"two","source":{"remoteSourceId":"r2"}},
 {"entryId":"three","source":{"remoteSourceId":"r3"}},{"entryId":"four","source":{"remoteSourceId":"r4"}}]}]}'),
 ('combined','library',1,1,0,'{"playlistId":"combined","ruleRevision":1,"bindings":[{"bindingId":"nested","kind":"playlist","targetId":"local"},
 {"bindingId":"platform","kind":"remote","targetId":"remote","entries":null}]}'),
 ('only-remote','library',4,1,3,'{"playlistId":"only-remote","bindings":[{"kind":"remote","bindingId":"platform","targetId":"remote","entries":null}],"ruleRevision":4,"snapshotRevision":3}');
 INSERT INTO remote_playlists(id,owner,instance_id,account_id,external_id,binding_revision,revision,document)
 VALUES('remote','library','provider','account','playlist',1,1,'{"Playlist":{"playlistId":"remote","revision":1,"bindingRevision":1}}');
 INSERT INTO remote_playlist_snapshots VALUES('remote',1,'library','{"entries":[{"entryId":"original","source":{"remoteSourceId":"r2"}}]}');
 INSERT INTO personal_playlist_snapshots VALUES('only-remote',3,'library','{"ruleRevision":4,"entries":[{"entryId":"old-head","source":{"remoteSourceId":"r2"}}]}');
 INSERT INTO playlist_hidden_rules VALUES
 ('local-entry','library','combined',1,'{"Rule":{"ruleId":"local-entry","active":true,"scope":"entry","source":{"remoteSourceId":"r2"},"bindingPath":["nested","b"],"entryId":"two"},"Allowed":[{"remoteSourceId":"r2"}]}'),
 ('remote-entry','library','combined',1,'{"Rule":{"ruleId":"remote-entry","active":true,"scope":"entry","source":{"remoteSourceId":"r2"},"bindingPath":["platform"],"entryId":"original"},"Allowed":[{"remoteSourceId":"r2"}]}'),
 ('whole','library','combined',1,'{"Rule":{"ruleId":"whole","active":true,"scope":"allSources","source":{"remoteSourceId":"r1"}},"Allowed":[{"remoteSourceId":"r1"}]}');
 INSERT INTO personal_collection_revisions(owner,kind,revision) VALUES('library','favorites',7);
 INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,forced_source_id,position,source_contribution)
 VALUES('library','favorites','','recording','recording','file',0,1),('library','recently-played','','file','recording','file',0,1);`)
}

func checkMigratedPlaylist(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	value := func(query string) string {
		t.Helper()
		var result string
		if err := db.QueryRowContext(ctx, query).Scan(&result); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return result
	}
	newID := value("SELECT id FROM tracks WHERE provider='provider' AND external_id='200'")
	missing := value("SELECT id FROM tracks WHERE provider='provider' AND external_id='400'")
	wantTracks := []string{"recording", newID, newID, missing}
	var list playlists.Playlist
	if err := json.Unmarshal([]byte(value("SELECT document FROM personal_playlists WHERE id='local'")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Bindings) != 1 || len(list.Bindings[0].Entries) != 4 || !list.Stale || list.RuleRevision != 3 {
		t.Fatal(list)
	}
	for i, id := range []string{"one", "two", "three", "four"} {
		e := list.Bindings[0].Entries[i]
		if e.ID != id || e.Source.Key() != "track:"+wantTracks[i] {
			t.Errorf("entry %d: %+v", i, e)
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT track_id,position,forced_source_id FROM music_playlist_entries WHERE playlist_id='local' ORDER BY position")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		var pos int
		var forced sql.NullString
		if err = rows.Scan(&id, &pos, &forced); err != nil {
			t.Fatal(err)
		}
		if pos != len(ids) || forced.Valid {
			t.Fatalf("unexpected membership: %v, %v", pos, forced)
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if !reflect.DeepEqual(ids, wantTracks) {
		t.Fatal(ids)
	}

	var track library.Track
	if err = json.Unmarshal([]byte(value("SELECT document FROM tracks WHERE external_id='200'")), &track); err != nil {
		t.Fatal(err)
	}
	if track.ID != newID || track.ProviderID != "provider" || track.Title == nil || *track.Title != "Selected" || track.Availability != "available" ||
		track.Album == nil || *track.Album != "Original album" || !reflect.DeepEqual(track.Composers, []string{"Composer"}) {
		t.Fatal(track)
	}
	var asset identification.Asset
	if err = json.Unmarshal([]byte(value("SELECT a.document FROM source_assets a JOIN tracks t ON t.asset_id=a.id WHERE t.external_id='200' AND t.root_id='online-audio' AND t.version='unversioned'")), &asset); err != nil {
		t.Fatal(err)
	}
	if track.Asset == nil || track.Asset.ID != asset.ID || asset.SourceTrackID != track.ID || !asset.Current || asset.Version != "unversioned" {
		t.Fatal(track.Asset, asset)
	}
	if !strings.Contains(value("SELECT document FROM tracks WHERE external_id='400'"), `"missing"`) {
		t.Fatal("Missing remote song was advertised as available")
	}

	for id, want := range map[string]string{"local-entry": "track:" + newID, "whole": "track:recording", "remote-entry": "remote:r2"} {
		var hide struct {
			Rule    playlists.HiddenRule
			Allowed []playlists.SourceRef
		}
		if err = json.Unmarshal([]byte(value("SELECT document FROM playlist_hidden_rules WHERE id='"+id+"'")), &hide); err != nil {
			t.Fatal(err)
		}
		if len(hide.Allowed) != 1 || hide.Allowed[0].Key() != want || hide.Rule.Source.Key() != want {
			t.Fatal(id, hide)
		}
	}
	for query, want := range map[string]string{
		"SELECT hide_revision FROM personal_playlists WHERE id='combined'":                                   "2",
		"SELECT rule_revision FROM personal_playlists WHERE id='only-remote'":                                "5",
		"SELECT revision FROM personal_collection_revisions WHERE owner='library' AND kind='favorites'":      "8",
		"SELECT coalesce(forced_source_id,'auto') FROM music_playlist_entries WHERE playlist_id='favorites'": "auto",
		"SELECT forced_source_id FROM music_playlist_entries WHERE playlist_id='recently-played'":            "file",
		"SELECT document FROM remote_playlist_snapshots":                                                     `{"entries":[{"entryId":"original","source":{"remoteSourceId":"r2"}}]}`,
	} {
		if got := value(query); got != want {
			t.Errorf("%s: got %q, want %q", query, got, want)
		}
	}
}
