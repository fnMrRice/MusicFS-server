package e2e_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

func TestActualInstallationSQLiteAndPluginArtifacts(t *testing.T) {
	bundle := os.Getenv("MUSICFS_RELEASE_ROOT")
	if bundle == "" {
		t.Skip("set MUSICFS_RELEASE_ROOT to a completed installation bundle")
	}
	installed := copyInstallation(t, bundle)
	cfg, err := config.Load(filepath.Join(installed, "configs", "server.example.yaml"), map[string]string{
		"ACCESS_TOKEN": "release-worker-validation-credential-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertInstallationPersistence(t, installed, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Run("storage-sqlite", func(t *testing.T) {
		store, err := storage.Open(ctx, cfg.Storage.Backend, storage.Options{
			DataRoot: t.TempDir(),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		const key = "installation-storage-roundtrip"
		payload := []byte("stored result")
		if err := store.SaveResult(ctx, domain.LibraryScope, "release-test", key, "digest", payload); err != nil {
			t.Fatal(err)
		}
		got, err := store.Result(ctx, domain.LibraryScope, "release-test", key, "digest")
		if err != nil || string(got) != string(payload) {
			t.Fatalf("packaged storage did not persist the result: %q: %v", got, err)
		}
	})
	entries, err := os.ReadDir(filepath.Join(installed, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "musicfs-plugins") || strings.Contains(entry.Name(), "dsp-gain") {
			t.Fatalf("package contains alternative plugin executable %s", entry.Name())
		}
	}
}
