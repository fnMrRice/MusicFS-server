package api_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/scraper/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/metadata/onlinescrape"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestScraperProxySettingsHTTPSchemaAuthorizationRevisionAndIsolation(t *testing.T) {
	server, _, _ := libraryHTTP(t)
	files := config.NewPluginOptionFiles(config.Config{DataRoot: t.TempDir()})
	cookie := login(t, server)
	scrapers, err := onlinescrape.NewWithSettings(online.Catalog(nil, online.Credentials{}), files)
	if err != nil {
		t.Fatal(err)
	}
	providers := scrapers.SettingsProviders()
	for i, provider := range providers {
		identity := &pluginproto.PluginIdentity{ID: provider.ID, Name: provider.Schema.Title}
		providers[i] = settings.BindDeclaration(provider, identity)
		if err := files.Register(identity); err != nil {
			t.Fatal(err)
		}
	}
	server.RegisterPluginSettings(settings.New(files, providers...))
	manager, err := plugincontrol.New(t.Context(), config.Config{PluginOptions: files}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	server.RegisterPluginManagement(manager)
	request := func(method, path string, input any, authenticated, csrf bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if authenticated {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "proxy-configuration-save")
		if csrf {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	const path = "/api/v1/plugin-settings/musicfs.scraper.bangumi"
	read := request("GET", path, nil, true, false)
	if read.Code != 200 {
		t.Fatal(read.Body.String())
	}
	testkit.ValidateHTTP(t, "PluginSettingsPage", read.Body.Bytes())
	var page settings.Page
	if err := json.Unmarshal(read.Body.Bytes(), &page); err != nil || page.Schema.Revision != "scraper-proxy-v1" || page.Revision != 0 || page.Values["proxyMode"] != "environment" {
		t.Fatal("incorrect scraper settings declaration", err)
	}
	expectedRevision := page.Revision
	valid := settings.Request{ExpectedRevision: &expectedRevision, SchemaRevision: page.Schema.Revision, Values: settings.Values{"proxyMode": "custom", "proxyUrl": "http://127.0.0.1:17890"}}
	if w := request("PUT", path, valid, true, false); w.Code != 403 {
		t.Fatal("scraper settings CSRF bypass")
	}
	if w := request("GET", path, nil, false, false); w.Code != 401 {
		t.Fatal("anonymous scraper settings exposed")
	}
	for _, values := range []settings.Values{{"proxyMode": "custom", "proxyUrl": ""}, {"proxyMode": "custom", "proxyUrl": "http://user:secret@proxy:7890"}, {"proxyMode": "custom", "proxyUrl": "file:///private"}, {"proxyMode": "custom", "proxyUrl": "http://proxy/path"}, {"proxyMode": "bad", "proxyUrl": ""}, {"proxyMode": "direct", "unknown": true}} {
		invalid := valid
		invalid.Values = values
		w := request("PUT", path, invalid, true, true)
		if w.Code != 400 || strings.Contains(w.Body.String(), "secret") {
			t.Fatalf("invalid proxy accepted or credential echoed: %s", w.Body.String())
		}
	}
	invalidSchema := valid
	invalidSchema.SchemaRevision = "stale-schema"
	if w := request("PUT", path, invalidSchema, true, true); w.Code != 400 {
		t.Fatal("stale settings schema accepted")
	}
	saved := request("PUT", path, valid, true, true)
	if saved.Code != 200 {
		t.Fatal(saved.Body.String())
	}
	testkit.ValidateHTTP(t, "PluginSettingsPage", saved.Body.Bytes())
	if err := json.Unmarshal(saved.Body.Bytes(), &page); err != nil || page.Revision != 1 || page.Values["proxyUrl"] != valid.Values["proxyUrl"] {
		t.Fatal("proxy settings not saved", err)
	}
	// 普通设置写入按修订冲突；相同 Idempotency-Key 不把旧修订转换为成功回放。
	if w := request("PUT", path, valid, true, true); w.Code != 409 {
		t.Fatal("stale settings revision accepted")
	}
	other := request("GET", "/api/v1/plugin-settings/musicfs.scraper.itunes", nil, true, false)
	if other.Code != 200 || strings.Contains(other.Body.String(), "17890") {
		t.Fatal("proxy settings crossed plugin boundary")
	}
	if w := request("POST", path+"/actions/execute", map[string]any{}, true, true); w.Code != 404 {
		t.Fatal("scraper undeclared action accepted")
	}
	if _, err := settings.New(files, providers...).Read(t.Context(), "other", "musicfs.scraper.bangumi"); err == nil {
		t.Fatal("another owner could read plugin settings")
	}
	managed := request("GET", "/api/v1/admin/plugins", nil, true, false)
	if managed.Code != 200 {
		t.Fatal(managed.Body.String())
	}
	testkit.ValidateHTTP(t, "PluginManagementSnapshot", managed.Body.Bytes())
	var management plugincontrol.Snapshot
	if err := json.Unmarshal(managed.Body.Bytes(), &management); err != nil {
		t.Fatal(err)
	}
	configurable := make(map[string]bool)
	for _, item := range management.Items {
		if strings.HasPrefix(item.Plugin.ID, "musicfs.scraper.") {
			configurable[item.Plugin.ID] = item.SettingsAvailable
		}
	}
	for _, source := range scrapers.List() {
		if !configurable[source.PluginID] {
			t.Fatal("scraper management snapshot omitted settings", source.PluginID)
		}
	}
	for _, id := range []string{"musicfs.scraper.netease", "musicfs.scraper.qqmusic"} {
		if !configurable[id] {
			t.Fatal("missing bundled platform scraper", id)
		}
	}
	for _, item := range management.Items {
		if item.Plugin.ID == "musicfs.scraper.bangumi" {
			if item.Plugin == nil || len(item.Plugin.Preference) == 0 || item.Runtime == nil || item.Runtime.Preference["proxyUrl"] != valid.Values["proxyUrl"] {
				t.Fatal("management snapshot omitted declared fields or scoped preference values")
			}
		} else if item.Runtime != nil && item.Runtime.Preference["proxyUrl"] == valid.Values["proxyUrl"] {
			t.Fatal("management snapshot exposed proxy settings under another plugin")
		}
	}
}
