package sourceaccess_test

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

// 服务端没有索引和 Content-Length 时，读取插件只公开已配置的单个文件。
func TestHTTPFileGrantScanAndPlayback(t *testing.T) {
	const payload = "ID3chunked remote song"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tracks/song.mp3" || r.URL.Query().Get("ticket") != "test" {
			t.Error("opened an unconfigured resource")
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, payload)
	}))
	defer s.Close()
	ctx := t.Context()
	loc := resource.Location{ID: "single", Protocol: "http", Root: s.URL + "/tracks/song.mp3?ticket=test"}
	reader := httpfile.Plugin{}
	root, err := reader.OpenRoot(ctx, loc, ".")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	page, err := resource.List(ctx, root, ".", "all", 0, 10)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Name != "song.mp3" || page.Entries[0].SizeBytes != nil {
		t.Fatalf("wrong entries: %+v %v", page, err)
	}
	if _, err := root.Open("other.mp3"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("opened a sibling: %v", err)
	}
	if _, err := reader.OpenRoot(ctx, loc, "tracks"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("selected an unconfigured subtree: %v", err)
	}
	access, err := sourceaccess.NewContext(ctx, []sourceaccess.RootConfig{{ID: "root", Subdirectory: ".", Reader: reader, Location: loc}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := access.Roots()[0]
	items, _, issues, _, err := access.EntriesWithExclusions(ctx, pluginproto.ScanScope{RootID: cfg.ID, RootIdentity: cfg.ExpectedIdentity, Recursive: true})
	if err != nil || len(items) != 1 || len(issues) != 0 || items[0].SizeBytes != int64(len(payload)) {
		t.Fatalf("scan: %+v %v %v", items, issues, err)
	}
	f, err := access.OpenIndexed(ctx, sourceaccess.Scope{TaskID: "play", UserID: "user", InstanceID: "instance"}, cfg.ID, items[0].RelativePath, items[0].ObservedVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil || string(data) != payload {
		t.Fatalf("playback: %q %v", data, err)
	}
}

func TestHTTPFileGrantRejectsSiblingRedirect(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/configured.mp3" {
			t.Error("followed redirect beyond the configured file")
			return
		}
		http.Redirect(w, r, "/sibling.mp3", http.StatusFound)
	}))
	defer s.Close()
	_, err := (httpfile.Plugin{}).OpenRoot(t.Context(), resource.Location{Protocol: "http", Root: s.URL + "/configured.mp3"}, ".")
	if err == nil {
		t.Fatal("accepted file redirect")
	}
}

func TestHTTPPackageVerifiesAvailableLengths(t *testing.T) {
	payload := packageWave()
	for _, tc := range []struct {
		name     string
		headSize int
		getSize  int
		changed  bool
	}{
		{"chunked_get", len(payload), -1, false},
		{"unreported_head", -1, len(payload), false},
		{"wrong_head", len(payload) + 1, -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				size := tc.getSize
				if r.Method == http.MethodHead {
					size = tc.headSize
				}
				if size >= 0 {
					w.Header().Set("Content-Length", strconv.Itoa(size))
					w.Header().Set("Last-Modified", "Mon, 30 Nov 2026 00:00:00 GMT")
				} else {
					w.(http.Flusher).Flush()
				}
				if r.Method == http.MethodGet {
					_, _ = w.Write(payload)
				}
			}))
			defer s.Close()
			access, err := sourceaccess.NewContext(t.Context(), []sourceaccess.RootConfig{{
				ID: "single", Subdirectory: ".", Reader: httpfile.Plugin{},
				Location: resource.Location{ID: "http", Protocol: "http", Root: s.URL + "/track.bin"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			tree, err := access.PackageSnapshot(t.Context(), "single", ".", pluginproto.ImportOptions{})
			if tc.changed {
				packageErrorCode(t, err, "RESOURCE_CHANGED")
				return
			}
			if err != nil || len(tree.Entries) != 2 || tree.Entries[1].Kind != "audio" || tree.Entries[1].SizeBytes != int64(len(payload)) {
				t.Fatalf("unexpected HTTP package = %+v, err = %v", tree, err)
			}
		})
	}
}
