package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

// 监听未选 PostgreSQL 插件的本机端口，连尝试建立的连接也能计入。
func watchIdlePostgres(t *testing.T, dataRoot string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		count := 0
		for {
			conn, err := listener.Accept()
			if err != nil {
				done <- count
				return
			}
			count++
			conn.Close()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		if count := <-done; count != 0 {
			t.Errorf("idle PostgreSQL plugin attempted %d connections", count)
		}
	})
	t.Setenv("MUSICFS_TEST_IDLE_DB_PASSWORD", domain.NewID())
	testkit.WriteDatabasePluginConfig(t, dataRoot, "postgres", map[string]string{
		"host": "127.0.0.1", "port": fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), "database": "idle", "user": "idle",
		"sslMode": "disable", "passwordEnv": "MUSICFS_TEST_IDLE_DB_PASSWORD",
	})
}

func assertDatabaseConfig(t *testing.T, c *client, catalog plugincontrol.Snapshot, backend string, options map[string]string) {
	t.Helper()
	for _, p := range catalog.Items {
		if p.Storage == nil {
			continue
		}
		if !p.SettingsAvailable || p.Runtime == nil || p.Plugin == nil || len(p.Plugin.Configuration) == 0 {
			t.Fatalf("database settings are absent for %s", p.Plugin.ID)
		}
		status, raw, _ := c.request(t, "GET", "/api/v1/plugin-settings/"+p.Plugin.ID, nil, "")
		var page settings.Page
		if status != 200 || json.Unmarshal(raw, &page) != nil {
			t.Fatalf("database settings unavailable for %s: %d", p.Plugin.ID, status)
		}
		testkit.ValidateHTTP(t, "PluginSettingsPage", raw)
		if len(page.Schema.Fields) != len(p.Plugin.Configuration) {
			t.Fatalf("incomplete database settings page for %s", p.Plugin.ID)
		}
		for _, field := range page.Schema.Fields {
			if !field.ReadOnly {
				t.Fatalf("database setting %s.%s must be read-only", p.Plugin.ID, field.Key)
			}
		}
		if p.Storage.Backend == backend {
			for key, want := range options {
				if fmt.Sprint(p.Runtime.Configuration[key]) != want || fmt.Sprint(page.Values[key]) != want {
					t.Fatalf("%s does not report its configured %s value", p.Plugin.ID, key)
				}
			}
		}
		if p.Storage.Backend == "postgres" {
			secret := []byte(os.Getenv("MUSICFS_TEST_IDLE_DB_PASSWORD"))
			if passwordFile := options["passwordFile"]; passwordFile != "" {
				var err error
				secret, err = os.ReadFile(passwordFile)
				if err != nil {
					t.Fatal(err)
				}
			}
			// 管理员为测试集群选择的短口令可能与用户名或字段名相同。
			item, err := json.Marshal(p)
			if err != nil || (len(secret) >= 24 && (bytes.Contains(raw, secret) || bytes.Contains(item, secret))) {
				t.Fatal("database management must only return password references")
			}
		}
	}
}

func assertPostgresConnections(t *testing.T, options map[string]string, want bool) {
	t.Helper()
	db := testkit.PostgresDatabase(t, options)
	var connected bool
	err := db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND usename = current_user AND application_name = 'MusicFS')`).Scan(&connected)
	if err != nil || connected != want {
		t.Fatalf("PostgreSQL server connection present=%v, want %v: %v", connected, want, err)
	}
}

func assertSQLiteFile(t *testing.T, path string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	const header = "SQLite format 3\x00"
	buf := make([]byte, len(header))
	if _, err := io.ReadFull(file, buf); err != nil || string(buf) != header {
		t.Fatalf("database at %s does not have a SQLite header: %v", path, err)
	}
}
