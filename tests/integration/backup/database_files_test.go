package backup_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/src/storage/backup"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestConfiguredDatabaseFilesRestoreToIndependentInstallation(t *testing.T) {
	ctx := t.Context()
	external := filepath.Join(t.TempDir(), "private.sqlite")
	doc, trackID, _ := configuredInstallation(t, map[string]string{"path": "providers/library.sqlite", "statePath": external})
	providers := filepath.Join(doc.Config.DataRoot, "providers")
	password := filepath.Join(providers, "password")
	const secret = "fixture-secret-unused-postgres"
	if err := os.WriteFile(password, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	testkit.WriteDatabasePluginConfig(t, doc.Config.DataRoot, "postgres", map[string]string{"passwordFile": password})
	const pgFile = "musicfs.plugin.storage.postgres.yaml"
	const sqliteFile = "musicfs.plugin.storage.sqlite.yaml"
	path := filepath.Join(doc.Config.DataRoot, "plugin-config", pgFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte("# "+secret+"\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	const plugin = "musicfs.plugin.test-backup"
	const instance = "fde39db7-04cf-4c25-a04c-75d763a0a6bc"
	state, err := plugindb.OpenBackend(ctx, config.PluginDatabaseBackend(doc.Config), external, plugin, instance)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.CompareAndSet(ctx, pluginproto.StateRequest{Key: "counter", Value: []byte("42")}); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(password, filepath.Join(providers, "credential-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(providers, "plugin-config.sqlite"), []byte("old state"), 0600); err != nil {
		t.Fatal(err)
	}
	oldSnapshot := filepath.Join(providers, "library.sqlite.before-unused")
	if err := os.WriteFile(oldSnapshot, []byte("old library snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(oldSnapshot, filepath.Join(providers, "migration-link")); err != nil {
		t.Fatal(err)
	}
	bundle, err := backup.Create(ctx, doc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Verify(ctx, bundle.Directory); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"password", "credential-link", "migration-link", "library.sqlite", "library.sqlite.before-unused", "library.sqlite.musicfs.lock"} {
		if _, err := os.Stat(filepath.Join(bundle.Directory, "state", "providers", name)); !os.IsNotExist(err) {
			t.Fatalf("backup included database deployment file %s, err=%v", name, err)
		}
	}
	result, err := backup.Restore(ctx, bundle.Directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	restored, err := config.Load(result.Configuration, map[string]string{"ACCESS_TOKEN": "restored-backup-test-only-token"})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Storage.Options["path"] != filepath.Join(restored.DataRoot, "musicfs.sqlite") ||
		config.PluginDatabasePath(restored) != filepath.Join(restored.DataRoot, filepath.FromSlash(plugindb.PortableStatePath)) {
		t.Fatalf("restore retained source paths: %+v", restored.Storage.Options)
	}
	for _, name := range []string{sqliteFile, pgFile} {
		raw, err := os.ReadFile(filepath.Join(result.Directory, "original", "plugin-config", name))
		if err != nil || bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("invalid archived database option file %s, err=%v", name, err)
		}
	}
	store, err := storage.Open(ctx, restored.Storage.Backend, storage.Options{DataRoot: restored.DataRoot, Values: restored.Storage.Options})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.FindTrack(ctx, "admin", trackID); err != nil {
		t.Fatal(err)
	}
	value, err := plugindb.ReadBackend(ctx, config.PluginDatabaseBackend(restored), config.PluginDatabasePath(restored), plugin, instance, "counter")
	if err != nil || value.Revision != 1 || string(value.Value) != "42" {
		t.Fatalf("restored private state = %+v, err = %v", value, err)
	}
	if err := os.Link(doc.Config.Storage.Options["path"], filepath.Join(providers, "linked-library")); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Create(ctx, doc, t.TempDir()); err == nil || !strings.Contains(err.Error(), "single hard link") {
		t.Fatalf("backup accepted a database with multiple local names, err=%v", err)
	}
	if err := os.WriteFile(path, []byte("configuration:\n  password: "+secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Create(ctx, doc, t.TempDir()); err == nil || !strings.Contains(err.Error(), "invalid database plugin settings") || strings.Contains(err.Error(), secret) {
		t.Fatal("backup accepted or disclosed an undeclared database credential")
	}
}
