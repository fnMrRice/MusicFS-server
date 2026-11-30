package webdav_test

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/webdav"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	davserver "golang.org/x/net/webdav"
)

func TestAuthorizedCollection(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "music", "live"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "music", "曲目 #1.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSICFS_TEST_DAV_PASSWORD", "private")
	dav := &davserver.Handler{Prefix: "/files", FileSystem: davserver.Dir(base), LockSystem: davserver.NewMemLS()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		user, password, ok := req.BasicAuth()
		if !ok || user != "music" || password != "private" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if req.URL.Path != "/files/music" && !strings.HasPrefix(req.URL.Path, "/files/music/") {
			t.Errorf("request outside collection: %s", req.URL.Path)
		}
		dav.ServeHTTP(w, req)
	}))
	defer server.Close()

	loc := resource.Location{Protocol: "webdav", Root: server.URL + "/files/", Username: "music", PasswordEnv: "MUSICFS_TEST_DAV_PASSWORD"}
	plugin := webdav.Plugin{}
	root, err := plugin.OpenRoot(t.Context(), loc, "music")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	page, err := resource.List(t.Context(), root, ".", "all", 0, 1)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Kind != "directory" || page.NextOffset == nil {
		t.Fatalf("directory page: %+v, %v", page, err)
	}
	page, err = resource.List(t.Context(), root, ".", "file", *page.NextOffset, 2)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].SizeBytes == nil || *page.Entries[0].SizeBytes != 5 {
		t.Fatalf("file page: %+v, %v", page, err)
	}
	data, err := fs.ReadFile(root, page.Entries[0].Name)
	if err != nil || string(data) != "hello" {
		t.Fatalf("read file: %q, %v", data, err)
	}
	if _, err := root.Open("../outside"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("outside path: %v", err)
	}
	if _, err := root.Open(".nomedia"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing entry: %v", err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Open("."); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed root: %v", err)
	}
}

func TestRejectOutsideRedirect(t *testing.T) {
	var contacted atomic.Bool
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { contacted.Store(true) }))
	defer outside.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, outside.URL+"/library/", http.StatusMovedPermanently)
	}))
	defer redirect.Close()
	_, err := (webdav.Plugin{}).OpenRoot(t.Context(), resource.Location{Protocol: "webdav", Root: redirect.URL + "/library"}, ".")
	if !errors.Is(err, fs.ErrPermission) || contacted.Load() {
		t.Fatalf("outside redirect followed: %v, %v", contacted.Load(), err)
	}
}

func TestLocationBoundary(t *testing.T) {
	for _, addr := range []string{
		"https://user:secret@dav.example/music", "https://dav.example/music?token=secret",
		"https://dav.example/music#tag", "https://dav.example:70000/music", "ftp://dav.example/music",
		"https://dav.example/music/%2e%2e/other", "https://dav.example/music%2Fother",
	} {
		if err := (webdav.Plugin{}).ValidateLocation(resource.Location{Protocol: "webdav", Root: addr}); err == nil {
			t.Errorf("accepted invalid collection URL %q", addr)
		}
	}
}
