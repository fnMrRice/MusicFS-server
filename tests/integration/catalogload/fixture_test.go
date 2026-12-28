// Package catalogload_test 使用临时曲库和回环 HTTP 测量可重复的读负载。
package catalogload_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/auth"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const pageSize = 16

var tracks = flag.Int("tracks", 128, "Number of synthetic tracks (64-100000)")

type workload struct {
	client      *http.Client
	base, token string
	pages       []page
}

type page struct {
	name, query    string
	offset, stride int
	expected       []byte
}

func trackTitle(index int) string { return fmt.Sprintf("Track %06d", index) }

// 走正常的扫描发布路径，包含来源、资产和歌手关系，无需媒体文件或现有数据库。
func publishTracks(t testing.TB, store *sqlite.Store, count int) {
	t.Helper()
	const provider = "316664dc-7106-5acd-8df7-88c9d0d9baef"
	ctx := t.Context()
	if _, _, err := store.Enqueue(ctx, domain.LibraryScope, provider, testkit.ScanPlan(provider), "catalog-load-seed"); err != nil {
		t.Fatal(err)
	}
	job, err := store.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	items := make([]library.Observation, count)
	for i := range items {
		title := trackTitle(i)
		file := title + ".wav"
		items[i] = library.Observation{
			Observation: pluginproto.Observation{
				ExternalID: file, RootID: provider, RelativePath: "fixture/" + file,
				DisplayName: file, ObservedVersion: "v1", MIME: "audio/wav", SizeBytes: 1024,
			},
			Title: &title, Artists: []string{fmt.Sprintf("Artist %02d", i%4)},
		}
	}
	if err = store.Publish(ctx, job, testkit.ScanPublication(job, items)); err != nil {
		t.Fatal(err)
	}
	if err = store.Finish(ctx, job, count, nil); err != nil {
		t.Fatal(err)
	}
}

func newWorkload(t testing.TB) *workload {
	t.Helper()
	if *tracks < pageSize*4 || *tracks > 100000 {
		t.Fatal("-tracks must be between 64 and 100000")
	}
	// 临时库逐版执行迁移。保留告警，避免初始化日志淹没压测指标。
	previous := slog.SetLogLoggerLevel(slog.LevelWarn)
	defer slog.SetLogLoggerLevel(previous)
	store, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	publishTracks(t, store, *tracks)
	token := domain.NewID()
	handler := api.New(api.Options{Auth: auth.New(token, nil), Logger: slog.New(slog.DiscardHandler)})
	handler.RegisterMusicLibrary(store)
	handler.RegisterPersonal(personal.New(store))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := server.Client()
	client.Timeout = 20 * time.Second
	client.Transport.(*http.Transport).MaxIdleConnsPerHost = max(1, *clients)
	first := fmt.Sprintf("?limit=%d", pageSize)
	w := &workload{client: client, base: server.URL + "/api/v1/library/", token: token,
		pages: []page{
			{name: "first", query: first, stride: 1},
			{name: "next", offset: pageSize, stride: 1},
			{name: "artist", query: first + "&q=Artist+00", stride: 4},
		},
	}
	// 先独立验证预热页的顺序和分页边界，计时阶段逐字节比较响应。
	for i := range w.pages {
		p := &w.pages[i]
		p.expected, err = w.get(t.Context(), p.query)
		if err != nil {
			t.Fatal(err)
		}
		var result music.TrackPage
		if err := json.Unmarshal(p.expected, &result); err != nil {
			t.Fatal(err)
		}
		more := p.offset+pageSize*p.stride < *tracks
		if len(result.Items) != pageSize || (result.NextAfter != nil) != more {
			t.Fatalf("%s: got %d tracks, next=%t", p.name, len(result.Items), result.NextAfter != nil)
		}
		for j, item := range result.Items {
			if item.ID == "" || item.Title != trackTitle(p.offset+j*p.stride) || len(item.Sources) != 1 {
				t.Fatalf("%s: unexpected track at position %d: %q", p.name, j, item.Title)
			}
		}
		if i == 0 {
			w.pages[1].query = first + "&after=" + url.QueryEscape(*result.NextAfter)
		}
	}
	return w
}

func (w *workload) get(ctx context.Context, query string) ([]byte, error) {
	return w.request(ctx, http.MethodGet, "tracks"+query)
}

func (w *workload) request(ctx context.Context, method, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	res, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d (request %s)", res.StatusCode, res.Header.Get("X-Request-ID"))
	}
	return io.ReadAll(res.Body)
}
