package bootstrap_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/app/bootstrap"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

func serverConfig(t *testing.T) config.Config {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return config.Config{ConfigVersion: 1, Listen: address, AccessToken: domain.NewID(), AllowLoopbackHTTP: true, AllowedOrigins: []string{"http://" + address},
		DataRoot: t.TempDir(), MediaRoot: t.TempDir(), CacheRoot: t.TempDir(), MaxSessions: 8, MaxProcessing: 2, MaxCacheBytes: 8 << 20,
		Hashing:        config.HashingConfig{MaxConcurrent: 1, BytesPerSecond: 4 << 20},
		Fingerprinting: config.FingerprintingConfig{MaxConcurrent: 1, TimeoutSeconds: 30},
		WriteBack:      config.WriteBackConfig{MaxFileBytes: 8 << 30}}
}

func serve(t *testing.T, cfg config.Config, options bootstrap.ServeOptions) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- bootstrap.ServeWithOptions(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), options)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				t.Error("server did not stop")
			}
		})
	}
	t.Cleanup(stop)
	base := "http://" + cfg.Listen
	client := &http.Client{Timeout: time.Second}
	// 首次启动包括数据库迁移和随包 WASI 的编译。就绪后立即继续。
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			once.Do(cancel)
			t.Fatalf("server startup failed: %v", err)
		default:
		}
		response, err := client.Get(base + "/api/v1/health/ready")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return base, stop
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("server did not become ready")
	return "", stop
}

func readJSON(t *testing.T, base, path string, cookie *http.Cookie, result any) int {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		t.Fatal(err)
	}
	return response.StatusCode
}

func browserCookie(t *testing.T, base, token string) *http.Cookie {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/api/v1/auth/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("token verification failed: %s", response.Status)
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == api.CookieName {
			return cookie
		}
	}
	t.Fatal("server did not return a browser cookie")
	return nil
}
