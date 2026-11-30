package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/metadata/onlinescrape"
	"github.com/fnMrRice/MusicFS-server/src/plugins/builtinplugins"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestWorkCoverCreationReadAndEdit(t *testing.T) {
	server, store, cookie := libraryHTTP(t)
	registry, err := contenttypes.New(builtinplugins.ContentTypes()...)
	if err != nil {
		t.Fatal(err)
	}
	server.RegisterWorks(works.New(store, registry))
	catalog, err := onlinescrape.New([]scraper.Plugin{discographyFixture{}})
	if err != nil {
		t.Fatal(err)
	}
	server.RegisterOnlineScrapers(catalog, store, nil, nil)
	call := func(method, path string, body any, key string, auth bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if auth {
			r.AddCookie(cookie)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: expected %d, got %d", method, path, status, w.Code)
		}
		return w
	}
	// 使用无压缩 PNG，覆盖超过 64 KiB 控制消息限制的真实图片上传。
	canvas := image.NewGray(image.Rect(0, 0, 300, 300))
	var img bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&img, canvas); err != nil {
		t.Fatal(err)
	}
	input := works.CreateRequest{ContentType: "cd_album", Title: "Concert", ExternalIDs: []works.ExternalID{}, Credits: []works.Credit{}, Tags: []string{},
		DiscTOC: "0:12000:25000", CoverImage: "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())}
	created := call("POST", "/api/v1/works", input, "create-cd-cover", true, 201).Body.Bytes()
	var album works.Work
	if err := json.Unmarshal(created, &album); err != nil || album.DiscTOC != input.DiscTOC || album.CoverPath != "/api/v1/works/"+album.ID+"/cover" {
		t.Fatalf("Missing cover reference or TOC: %+v %v", album, err)
	}
	testkit.ValidateHTTP(t, "Work", created)
	if !bytes.Equal(call("POST", "/api/v1/works", input, "create-cd-cover", true, 201).Body.Bytes(), created) {
		t.Fatal("Create replay changed the cover")
	}
	cover := call("GET", album.CoverPath, nil, "", true, 200)
	if !bytes.Equal(cover.Body.Bytes(), img.Bytes()) || cover.Header().Get("Content-Type") != "image/png" {
		t.Fatal("Returned unexpected local artwork")
	}
	call("GET", album.CoverPath, nil, "", false, 401)
	if _, _, err := store.WorkCover(t.Context(), "other", album.ID); err == nil {
		t.Fatal("Private artwork exposed to another owner")
	}
	path := "/api/v1/works/" + album.ID
	call("PUT", path, works.UpdateRequest{ExpectedRevision: 1, Title: "Edited", ExternalIDs: []works.ExternalID{}, Credits: []works.Credit{}, Tags: []string{}}, "edit-cd-cover", true, 200)
	for _, target := range []string{path, "/api/v1/works?contentType=cd_album"} {
		body := call("GET", target, nil, "", true, 200).Body.String()
		if !strings.Contains(body, album.CoverPath) || !strings.Contains(body, input.DiscTOC) || strings.Contains(body, "base64") {
			t.Fatal("Missing references or exposed embedded artwork", target)
		}
	}
	alt := input
	alt.CoverImage, alt.CoverURL = "", "https://art.example/front.jpg"
	call("POST", "/api/v1/works", alt, "create-cd-cover", true, 409)
	remote := call("POST", "/api/v1/works", alt, "create-remote-cover", true, 201).Body.String()
	if !strings.Contains(remote, alt.CoverURL) {
		t.Fatal("Missing remote artwork")
	}
	for _, tc := range []struct{ image, url, toc, kind string }{
		{input.CoverImage, alt.CoverURL, "", "cd_album"},
		{"", "https://unlisted.example/front.png", "", "cd_album"},
		{"", "https://user@art.example/front.png", "", "cd_album"},
		{"data:image/png;base64,bm90LXBuZw==", "", "", "cd_album"},
		{"", "", "00:5", "cd_album"},
		{input.CoverImage, "", "", "asmr"},
	} {
		alt.CoverImage, alt.CoverURL, alt.DiscTOC, alt.ContentType = tc.image, tc.url, tc.toc, tc.kind
		call("POST", "/api/v1/works", alt, "reject-cd-cover", true, 400)
	}
	// 确认选择新的刮削封面后，它在列表及详情中覆盖创建时的初始图。
	selected := works.ScrapedField{Field: "artwork", PluginID: "fixture", CandidateToken: "selection-token",
		Item: scraper.Item{ID: "another", Title: "Other artwork", ImageURL: "https://art.example/new.jpg"}}
	if _, err := store.SelectWorkScrapedField(t.Context(), "admin", album.ID, 2, selected, "replace-created-cover"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(call("GET", path, nil, "", true, 200).Body.String(), selected.Item.ImageURL) {
		t.Fatal("Selected artwork did not supersede the original cover")
	}
}
