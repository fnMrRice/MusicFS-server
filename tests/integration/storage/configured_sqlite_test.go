package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

func TestConfiguredSQLiteLocksBothDatabasesAcrossDeployments(t *testing.T) {
	ctx := context.Background()
	root, other, shared := t.TempDir(), t.TempDir(), t.TempDir()
	first := storage.Options{DataRoot: root, Values: map[string]string{"path": "library/db", "statePath": filepath.Join(shared, "db")}}
	main, state, err := options.Paths(root, first.Values)
	if err != nil || main != filepath.Join(root, "library", "db") || state != filepath.Join(shared, "db") {
		t.Fatalf("resolved paths: %s, %s, %v", main, state, err)
	}
	store, err := storage.Open(ctx, "sqlite", first)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, cfg := range []map[string]string{{"path": main}, {"statePath": state}} {
		peer := storage.Options{DataRoot: other, Values: cfg}
		if instance, err := storage.Open(ctx, "sqlite", peer); err == nil {
			instance.Close()
			t.Fatal("another deployment opened a shared database")
		} else if detail := new(domain.Error); !errors.As(err, &detail) || detail.Code != "CONFLICT" {
			t.Fatalf("unexpected conflict error: %v", err)
		}
	}
	if _, err := storage.OpenMaintenance(ctx, "sqlite", storage.Options{DataRoot: other, Values: map[string]string{"path": main}}); err == nil {
		t.Fatal("maintenance opened a live database")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	maintenance, err := storage.OpenMaintenance(ctx, "sqlite", first)
	if err != nil {
		t.Fatal(err)
	}
	if err := maintenance.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, options.DefaultPath), filepath.Join(other, options.DefaultPath), state} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected database at %s: %v", path, err)
		}
	}
}

func TestSQLiteRejectsOverlappingConfiguredDatabases(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"db", "db-shm", "db-journal", "db-wal", "db.before-001", "db" + options.LockSuffix, "db.lock", "db/nested"} {
		for _, pair := range [][2]string{{"db", name}, {name, "db"}} {
			if _, _, err := options.Paths(root, map[string]string{"path": pair[0], "statePath": pair[1]}); err == nil {
				t.Fatalf("accepted overlapping paths %v", pair)
			}
		}
	}
	if options.DefaultStatePath != plugindb.PortableStatePath {
		t.Fatal("default plugin state location differs from the portable SQLite layout")
	}
}
