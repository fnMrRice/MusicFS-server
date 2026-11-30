package storage_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/migrations"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
)

func TestFingerprintIdentityMigrationArchivesOldInputsAndAllowsRecompute(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fingerprints.sqlite")
	db := openMigrationFixture(t, path)
	db.SetMaxOpenConns(1)
	steps, err := migrations.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if step.Version > 33 {
			break
		}
		if _, err = db.Exec(step.SQL); err != nil {
			t.Fatal(step.Version, err)
		}
		if _, err = db.Exec("INSERT INTO schema_migrations VALUES(?)", step.Version); err != nil {
			t.Fatal(err)
		}
	}
	seedMigrationUser(t, db)
	old := &sqlite.Store{DB: db}
	// 直接按版本 033 的结构保存观测和资源，避免当前扫描队列依赖后续迁移新增的字段。
	if _, err = db.Exec(`INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
		VALUES('preserved-track','admin','local','preserved-track','music','preserved.mp3','v1','preserved-asset','audio/mpeg',1000,
		'{"sourceTrackId":"preserved-track","providerInstanceId":"local","displayName":"preserved.mp3","artists":[],"availability":"available","assetId":"preserved-asset","asset":{"assetId":"preserved-asset","sourceTrackId":"preserved-track","version":"v1","current":true,"fileSizeBytes":1000}}')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO source_assets(id,owner,track_id,version,current,document,created_at)
		SELECT asset_id,owner,id,version,1,json_extract(document,'$.asset'),'2025-01-01T00:00:00Z' FROM tracks WHERE id='preserved-track'`); err != nil {
		t.Fatal(err)
	}
	var document []byte
	if err := db.QueryRow("SELECT document FROM tracks WHERE owner='admin' AND external_id='preserved-track'").Scan(&document); err != nil {
		t.Fatal(err)
	}
	var track library.Track
	if err = json.Unmarshal(document, &track); err != nil {
		t.Fatal(err)
	}
	job := fpClaim(t, old, fpTarget(track))
	publication, raw := fpPublication(t, job)
	files := fpFiles(t, t.TempDir())
	fpAdvance(t, old, files, publication, raw, "finished")
	target := fpTarget(track)
	target.StartMs++
	queued, _, err := old.QueueFingerprint(ctx, "admin", target, domain.NewID(), false)
	if err != nil {
		t.Fatal(err)
	}
	// 将新建夹具还原为迁移前的工具字段，确认运行代码不会再解码这些旧任务。
	for _, table := range []string{"fingerprint_jobs", "fingerprint_indexes", "media_publications"} {
		if _, err = db.Exec("UPDATE " + table + " SET document=replace(CAST(document AS TEXT),'\"analyzer\":','\"fpcalc\":')"); err != nil {
			t.Fatal(err)
		}
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err = os.Stat(path + ".before-034"); err != nil {
		t.Fatal("migration backup missing", err)
	}
	for _, id := range []string{job.ID, queued.ID} {
		if _, err = current.GetFingerprintJob(ctx, "admin", id); err == nil {
			t.Fatal("retired task remained runnable or publicly readable")
		}
	}
	var count int
	if err = current.DB.QueryRow("SELECT COUNT(*) FROM retired_fingerprint_evidence WHERE instr(CAST(document AS TEXT),'\"fpcalc\":')>0").Scan(&count); err != nil || count != 3 {
		t.Fatal("old evidence audit was not preserved", count, err)
	}
	if err = current.DB.QueryRow("SELECT COUNT(*) FROM fingerprint_indexes").Scan(&count); err != nil || count != 0 {
		t.Fatal("obsolete evidence remained eligible", err)
	}
	if err = current.DB.QueryRow("SELECT COUNT(*) FROM idempotency WHERE substr(route,1,12)='fingerprint/'").Scan(&count); err != nil || count != 0 {
		t.Fatal("old task replay survived migration", err)
	}
	p, err := current.GetPublication(ctx, "admin", publication.ID)
	if err != nil || p.Status != "aborted" {
		t.Fatal("old publication was not retired consistently", err)
	}
	if err = current.DB.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='users'").Scan(&count); err != nil || count != 0 {
		t.Fatal("unrelated data changed", err)
	}
	tracks, err := current.ListTracks(ctx, "admin", "local", "", 10)
	if err != nil || len(tracks.Items) != 1 || tracks.Items[0].ID != track.ID {
		t.Fatal("track identity changed", err)
	}
	if _, _, err = current.QueueFingerprint(ctx, "admin", fpTarget(track), domain.NewID(), false); err != nil {
		t.Fatal("recomputation was blocked", err)
	}
}
