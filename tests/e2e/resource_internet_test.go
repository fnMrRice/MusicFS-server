package e2e_test

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/playback"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"golang.org/x/net/webdav"
)

func TestInternetResourceScanAndPlayback(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	share := t.TempDir()
	if err := os.MkdirAll(filepath.Join(share, "allowed", "booklet"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"allowed/first.wav", "outside.wav"} {
		if err := os.WriteFile(filepath.Join(share, name), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("HTTP", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/first.wav" {
				t.Errorf("unexpected HTTP resource request for %q", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			// 测试未提供 Content-Length 的单文件资源。
			w.Header().Set("Content-Type", "audio/wav")
			w.(http.Flusher).Flush()
			_, _ = w.Write(payload)
		}))
		defer server.Close()
		internetResourceWorkflow(t, resource.Location{ID: "remote", Protocol: "http", Root: server.URL + "/first.wav"}, payload)
	})
	t.Run("WebDAV", func(t *testing.T) {
		server := httptest.NewServer(&webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(share), LockSystem: webdav.NewMemLS()})
		defer server.Close()
		internetResourceWorkflow(t, resource.Location{ID: "remote", Protocol: "webdav", Root: server.URL + "/dav/"}, payload)
	})
	t.Run("FTP", func(t *testing.T) {
		port := startTestFTP(t, share)
		internetResourceWorkflow(t, resource.Location{ID: "remote", Protocol: "ftp", Host: "127.0.0.1", Port: port, Root: "/"}, payload)
	})
}

func internetResourceWorkflow(t *testing.T, loc resource.Location, payload []byte) {
	t.Helper()
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	allowed, denied := "resource://remote/allowed", "resource://remote"
	if loc.Protocol == "http" {
		allowed, denied = "resource://remote", "resource://unconfigured"
	}
	cfg, base := yamlServiceConfig(t)
	cfg.ResourceLocations = config.ResourceLocations{loc}
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{
		InstanceID: instance, Enabled: true, Permissions: &config.Permissions{ReadDirectories: []string{allowed}},
	}}}}
	disableLocalLyricsImport(&cfg)
	stop := startAudioYAMLServer(t, writeYAMLConfiguration(t, cfg), cfg, base)
	defer stop()
	c := login(t, base, cfg.AccessToken)
	prefix := "/api/v1/admin/plugin-instances/" + instance
	code, raw, _ := c.request(t, "GET", prefix+"/directories?kind=all&path="+url.QueryEscape(denied), nil, "")
	if code != http.StatusForbidden {
		t.Fatalf("ungranted directory: %d %s", code, raw)
	}
	for _, kind := range []string{"all", "directory", "file"} {
		code, raw, _ = c.request(t, "GET", prefix+"/directories?kind="+kind+"&path="+url.QueryEscape(allowed), nil, "")
		var page plugincontrol.Directories
		if code != http.StatusOK || json.Unmarshal(raw, &page) != nil || page.NextCursor != nil {
			t.Fatalf("directory listing (%s): %d %s", kind, code, raw)
		}
		want := map[string]string{}
		if kind != "directory" {
			want["first.wav"] = "file"
		}
		if kind != "file" && loc.Protocol != "http" {
			want["booklet"] = "directory"
		}
		if len(page.Items) != len(want) {
			t.Fatalf("unexpected listing (%s): %+v", kind, page.Items)
		}
		for _, item := range page.Items {
			if want[item.Name] != item.Kind || item.Path != allowed+"/"+item.Name {
				t.Fatalf("unexpected resource entry: %+v", item)
			}
			if item.Kind == "file" && loc.Protocol != "http" && (item.SizeBytes == nil || *item.SizeBytes != int64(len(payload))) {
				t.Fatalf("incorrect file size: %+v", item)
			}
			delete(want, item.Name)
		}
	}
	op := libraryManagementChange(t, c, prefix+"/configuration", map[string]any{
		"musicRoots": []config.MusicRoot{{ID: "music", Name: "Music", Path: allowed}},
	})
	waitLibraryOperation(t, c, op.ID)
	tracks := scanProvider(t, c, instance, "remote-file-scan")
	track, ok := tracks["first.wav"]
	if len(tracks) != 1 || !ok {
		t.Fatalf("unexpected remote library: %v", tracks)
	}
	input := playback.CreateRequest{SourceTrackID: track.ID, Capabilities: playback.Capabilities{HTMLAudio: true, Formats: []playback.Format{{MIME: "audio/wav", CanPlay: "probably"}}}}
	code, raw, _ = c.request(t, "POST", "/api/v1/playback/sessions", input, "remote-file-playback")
	var d playback.Description
	if code != http.StatusCreated || json.Unmarshal(raw, &d) != nil || d.StreamURL == "" {
		t.Fatalf("create playback: %d %s", code, raw)
	}
	code, raw, _ = c.request(t, "GET", d.StreamURL, nil, "")
	if code != http.StatusOK || !bytes.Equal(raw, payload) {
		t.Fatalf("remote playback: status %d, got %d bytes, want %d", code, len(raw), len(payload))
	}
	if code, _, _ := c.request(t, "DELETE", "/api/v1/playback/sessions/"+d.SessionID, nil, ""); code != http.StatusNoContent {
		t.Fatalf("close playback: %d", code)
	}
}

// 指定已安装 pyftpdlib 的 Python 后，用独立 FTP 服务验证完整产品流程。
func startTestFTP(t *testing.T, directory string) int {
	t.Helper()
	python := os.Getenv("MUSICFS_TEST_FTP_PYTHON")
	if python == "" {
		t.Skip("set MUSICFS_TEST_FTP_PYTHON to run the FTP end-to-end test")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().(*net.TCPAddr)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-m", "pyftpdlib", "-i", "127.0.0.1", "-p", strconv.Itoa(addr.Port), "-d", directory)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		select {
		case <-done:
			t.Fatalf("FTP server exited during startup: %v", cmd.ProcessState)
		default:
		}
		conn, err := net.DialTimeout("tcp4", addr.String(), 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return addr.Port
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("FTP server startup timed out")
	return 0
}
