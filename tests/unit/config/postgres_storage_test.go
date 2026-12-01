package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/postgres/options"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
)

const requiredPostgresFields = "    host: db.invalid\n    database: musicfs\n    user: musicfs\n"

func writeDatabaseYAML(t *testing.T, root, backend, fields string) {
	t.Helper()
	dir := filepath.Join(root, "data", "plugin-config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "musicfs.plugin.storage."+backend+".yaml"), []byte("configuration:\n"+fields), 0600); err != nil {
		t.Fatal(err)
	}
}

func parsePostgres(t *testing.T, fields string) (*config.Document, error) {
	t.Helper()
	root := t.TempDir()
	writeDatabaseYAML(t, root, "postgres", fields)
	return config.ParseDocument([]byte(minimalYAML+"plugins: []\nstorage: {backend: postgres}\n"), filepath.Join(root, "server.yaml"),
		map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"})
}

func TestPostgresStorageMinimalYAMLAndCredentialPaths(t *testing.T) {
	doc, err := parsePostgres(t, requiredPostgresFields)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := options.Parse(doc.Config.Storage.Options)
	if err != nil || settings.Port != "5432" || settings.SSLMode != "verify-full" {
		t.Fatalf("unexpected PostgreSQL defaults: %q %q, %v", settings.Port, settings.SSLMode, err)
	}
	doc, err = parsePostgres(t, requiredPostgresFields+"    passwordFile: secrets/password\n    sslRootCert: tls/root.pem\n")
	if err != nil {
		t.Fatal(err)
	}
	for field, path := range map[string]string{"passwordFile": "secrets/password", "sslRootCert": "tls/root.pem"} {
		want := filepath.Join(doc.Config.DataRoot, "plugin-config", filepath.FromSlash(path))
		if got := doc.Config.Storage.Options[field]; got != want {
			t.Errorf("%s path resolved to %q, expected %q", field, got, want)
		}
	}
	if _, err := parsePostgres(t, requiredPostgresFields+"    passwordEnv: MUSICFS_TEST_UNSET_CREDENTIAL\n    sslRootCert: ''\n"); err != nil {
		t.Fatal(err)
	}
}

func TestDatabaseSelectionReadsWithoutCreatingConfiguration(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "server.yaml")
	overrides := map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}
	_, err := config.ParseDocument([]byte(minimalYAML+"plugins: []\nstorage: {backend: postgres}\n"), path, overrides)
	if err == nil || !strings.Contains(err.Error(), "musicfs.plugin.storage.postgres.yaml") || !strings.Contains(err.Error(), "requires host, database and user") {
		t.Fatalf("expected missing PostgreSQL configuration details: %v", err)
	}
	sqlite := []byte(minimalYAML + "plugins: []\nstorage: {backend: sqlite}\n")
	if _, err := config.ParseDocument(sqlite, path, overrides); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "data")); !os.IsNotExist(err) {
		t.Fatalf("parsing database options created data files: %v", err)
	}
	writeDatabaseYAML(t, root, "postgres", "  port: broken\n")
	if _, err := config.ParseDocument(sqlite, path, overrides); err != nil {
		t.Fatalf("inactive PostgreSQL configuration blocked SQLite: %v", err)
	}
}

func TestPostgresStorageRejectsInvalidOptionsBeforeOpeningDatabase(t *testing.T) {
	const secret = "private-option-sentinel"
	cases := []struct {
		name, fields, message string
	}{
		{"plaintext password", requiredPostgresFields + "    password: " + secret + "\n", "invalid database plugin settings"},
		{"unknown key", requiredPostgresFields + "    " + secret + ": unused\n", "invalid database plugin settings"},
		{"two password sources", requiredPostgresFields + "    passwordFile: " + secret + "\n    passwordEnv: PRIVATE_SECRET\n", "select one PostgreSQL password source"},
		{"missing host", "    database: musicfs\n    user: musicfs\n", "requires host, database and user"},
		{"blank database", strings.Replace(requiredPostgresFields, "database: musicfs", "database: '   '", 1), "requires host, database and user"},
		{"empty user", strings.Replace(requiredPostgresFields, "user: musicfs", "user: ''", 1), "requires host, database and user"},
		{"empty port", requiredPostgresFields + "    port: ''\n", "invalid database plugin settings"},
		{"zero port", requiredPostgresFields + "    port: 0\n", "invalid PostgreSQL port"},
		{"large port", requiredPostgresFields + "    port: 65536\n", "invalid PostgreSQL port"},
		{"invalid port", requiredPostgresFields + "    port: " + secret + "\n", "invalid database plugin settings"},
		{"empty TLS mode", requiredPostgresFields + "    sslMode: ''\n", "invalid database plugin settings"},
		{"invalid TLS mode", requiredPostgresFields + "    sslMode: " + secret + "\n", "invalid database plugin settings"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePostgres(t, tt.fields)
			if err == nil || !strings.Contains(err.Error(), tt.message) || strings.Contains(err.Error(), secret) {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}
