package resources_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
)

type client struct {
	http *http.Client
	base string
}

func login(t *testing.T, base, token string) *client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	check(t, err)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	c := &client{http: &http.Client{Jar: jar, Transport: transport, Timeout: 20 * time.Second}, base: base}
	r, _ := http.NewRequest("GET", base+"/api/v1/auth/status", nil)
	r.Header.Set("Origin", base)
	r.Header.Set("Authorization", "Bearer "+token)
	response, err := c.http.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body struct {
		Authenticated bool
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&body) != nil || !body.Authenticated {
		t.Fatal("login failed", response.StatusCode)
	}
	return c
}

func (c *client) request(method, path string, value any, key string, target any) error {
	var body io.Reader
	if value != nil {
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, c.base+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Origin", c.base)

	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	response, err := c.http.Do(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		b, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("%s %s: %d %s", method, path, response.StatusCode, b)
	}
	if target != nil {
		return json.NewDecoder(response.Body).Decode(target)
	}
	_, err = io.Copy(io.Discard, response.Body)
	return err
}

func scan(t *testing.T, c *client, files int) []library.Track {
	t.Helper()
	var providers struct {
		Items []library.Provider `json:"items"`
	}
	check(t, c.request("GET", "/provider-instances", nil, "", &providers))
	i := slices.IndexFunc(providers.Items, func(p library.Provider) bool { return p.ID == localInstance })
	if i < 0 || providers.Items[i].Configuration == nil {
		t.Fatal("missing local provider configuration")
	}
	p := providers.Items[i]
	if len(p.Roots) != 1 || p.Roots[0].ID != "local" {
		t.Fatalf("unexpected synthetic source roots: %+v", p.Roots)
	}
	var accepted struct {
		ID string `json:"jobId"`
	}
	check(t, c.request("POST", "/provider-instances/"+p.ID+"/scan-jobs", map[string]any{
		"mode": "full", "schemaRevision": p.Configuration.SchemaRevision, "rootIds": []string{"local"}, "options": map[string]any{},
	}, "resource-scan", &accepted))
	for deadline := time.Now().Add(2*time.Minute + time.Duration(files)*time.Second); ; {
		var job jobs.Job
		check(t, c.request("GET", "/scan-jobs/"+accepted.ID, nil, "", &job))
		if job.Status == "succeeded" {
			break
		}
		if jobs.IsTerminal(job.Status) || time.Now().After(deadline) {
			t.Fatal("scan failed", job.Status, job.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var tracks []library.Track
	seen := make(map[string]bool)
	const base = "/source-tracks?limit=200&providerInstanceId="
	for path := base + p.ID; ; {
		var page library.Page
		check(t, c.request("GET", path, nil, "", &page))
		for _, track := range page.Items {
			if track.ID == "" || seen[track.ID] {
				t.Fatal("empty or repeated source track ID")
			}
			seen[track.ID] = true
			tracks = append(tracks, track)
		}
		if page.NextCursor == nil {
			break
		}
		if len(page.Items) == 0 || len(tracks) >= files {
			t.Fatal("unexpected synthetic source pagination")
		}
		path = base + p.ID + "&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if len(tracks) != files {
		t.Fatalf("expected %d synthetic sources, got %d", files, len(tracks))
	}
	return tracks
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
