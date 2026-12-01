package backup_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/src/storage/backup"
)

func TestBackupRejectsUnregisteredExecutableForStorage(t *testing.T) {
	doc, _, _ := installation(t)
	doc.Config.Storage = config.StorageConfig{Backend: "plugin", Executable: filepath.Join(t.TempDir(), "alternate-worker")}
	if _, err := backup.Create(t.Context(), doc, t.TempDir()); err == nil {
		t.Fatal("backup accepted an unregistered storage implementation")
	}
}

func TestBackupUsesSelectedBackendAndRestoresWithoutExecutingIt(t *testing.T) {
	doc, trackID, _ := installation(t)
	ctx := context.Background()
	driver := sqlite.Driver()
	driver.Name = "portable-" + domain.NewID()
	driver.Identity.ID = "musicfs.plugin.storage." + driver.Name
	driver.SnapshotName = "portable.sqlite"
	openMaintenance := driver.OpenMaintenance
	maintenanceCalls := 0
	runtimeCalls := 0
	driver.OpenMaintenance = func(ctx context.Context, options storage.Options) (storage.Maintenance, error) {
		maintenanceCalls++
		return openMaintenance(ctx, options)
	}
	driver.Open = func(context.Context, storage.Options) (storage.Backend, error) {
		runtimeCalls++
		return nil, domain.Fail("UNSUPPORTED", "Runtime must not execute during backup or restore")
	}
	if err := storage.Register(driver); err != nil {
		t.Fatal(err)
	}
	doc.Config.Storage = config.StorageConfig{Backend: driver.Name}
	bundle, err := backup.Create(ctx, doc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Manifest.StorageBackend != driver.Name || maintenanceCalls != 1 {
		t.Fatalf("wrong backup backend: %s, calls: %d", bundle.Manifest.StorageBackend, maintenanceCalls)
	}
	if _, err = backup.Verify(ctx, bundle.Directory); err != nil {
		t.Fatal(err)
	}
	restored, err := backup.Restore(ctx, bundle.Directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	if maintenanceCalls != 1 || runtimeCalls != 0 {
		t.Fatalf("backup verification or restore invoked custom backend: maintenance=%d, runtime=%d", maintenanceCalls, runtimeCalls)
	}
	loaded, err := config.Load(restored.Configuration, map[string]string{"ACCESS_TOKEN": domain.NewID()})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Storage.Backend != "sqlite" || loaded.Storage.Executable != "" ||
		loaded.Storage.Options["path"] != filepath.Join(loaded.DataRoot, "musicfs.sqlite") ||
		loaded.Storage.Options["statePath"] != filepath.Join(loaded.DataRoot, "providers", "plugin-config.sqlite") {
		t.Fatalf("restore retained external storage authority: %+v", loaded.Storage)
	}
	store, err := storage.Open(ctx, loaded.Storage.Backend, storage.Options{DataRoot: loaded.DataRoot})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.FindTrack(ctx, "admin", trackID); err != nil {
		t.Fatalf("portable restore lost library: %v", err)
	}
}

func TestLegacyBackupDefaultsToSQLiteAndUnknownBackendFailsClosed(t *testing.T) {
	doc, _, _ := installation(t)
	ctx := context.Background()
	bundle, err := backup.Create(ctx, doc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeManifest := func() {
		raw, err := json.Marshal(bundle.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(bundle.Directory, "bundle.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	bundle.Manifest.StorageBackend = ""
	writeManifest()
	if _, err = backup.Verify(ctx, bundle.Directory); err != nil {
		t.Fatalf("legacy backup without backend identity rejected: %v", err)
	}
	bundle.Manifest.StorageBackend = "missing-storage-backend"
	writeManifest()
	if _, err = backup.Verify(ctx, bundle.Directory); err == nil {
		t.Fatal("unknown snapshot backend accepted")
	}
	destination := filepath.Join(t.TempDir(), "untouched")
	if _, err = backup.Restore(ctx, bundle.Directory, destination); err == nil {
		t.Fatal("unknown snapshot backend restored")
	}
	if _, err = os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("unknown snapshot backend created restore directory: %v", err)
	}
}
