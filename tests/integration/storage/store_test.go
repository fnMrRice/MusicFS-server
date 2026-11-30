package storage_test

import (
	"context"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"path/filepath"
	"testing"
)

func TestMigrationPersistenceBackupAndCancellation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	s, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.PutPluginSettings(ctx, "admin", "sample", 0, map[string]any{"value": "saved"}); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.sqlite")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for _, p := range []string{path, backup} {
		s, err = sqlite.Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.GetPluginSettings(ctx, "admin", "sample")
		if err != nil || got.Values["value"] != "saved" {
			t.Fatal("settings did not persist", err)
		}
		s.Close()
	}
	s, err = sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.DB.ExecContext(cancelled, "UPDATE library_revision SET revision=42 WHERE singleton=1"); err == nil {
		t.Fatal("cancelled write succeeded")
	}
}

func TestNewerDatabaseIsRejected(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "newer.sqlite")
	s, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.ExecContext(ctx, "INSERT INTO schema_migrations VALUES(999)"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = sqlite.Open(ctx, path); err == nil {
		s.Close()
		t.Fatal("newer schema accepted")
	}
}
