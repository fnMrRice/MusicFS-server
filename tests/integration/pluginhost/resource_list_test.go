package pluginhost_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

func TestResourceListRPCUsesActiveSourceScanGrant(t *testing.T) {
	cfg := localConfig(t, "resource-list")
	dir, controls := cfg.Roots[0].Path, cfg.Args[1]
	for _, name := range []string{"notes.txt", ".hidden", "excluded.txt", "disc/song.lrc", "disc/deeper/note.txt", "blocked/.nomedia", "blocked/child/note.txt"} {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := startLocal(t, cfg)
	scope := pluginproto.ScanScope{RootID: "one", Recursive: true, MaxDepth: 1, SkipHidden: true, RespectNoMedia: true, ExcludePatterns: []string{"excluded.txt"}}
	for _, root := range w.Access.Roots() {
		if root.ID == "one" {
			scope.RootIdentity = root.ExpectedIdentity
		}
	}
	scan := pluginproto.ScanRequest{RootID: scope.RootID, ScanID: "listing", Generation: 1, Limit: 100, Scope: scope, PlanDigest: strings.Repeat("b", 64)}
	var expired string
	for _, tc := range []struct {
		path, kind, root, code string
		expired                bool
		depth                  int
		names                  []string
	}{
		{path: ".", names: []string{"disc", "notes.txt"}},
		{path: ".", kind: "directory", names: []string{"disc"}},
		{path: ".", kind: "file", names: []string{"notes.txt"}},
		{path: "disc", names: []string{"song.lrc"}},
		{path: "disc/deeper", code: "ACCESS_DENIED"},
		{path: "blocked", code: "ACCESS_DENIED"},
		{path: "blocked/child", depth: 2, code: "ACCESS_DENIED"},
		{path: ".", root: "two", code: "ACCESS_DENIED"},
		{path: ".", expired: true, code: "ACCESS_DENIED"},
	} {
		req := pluginproto.ResourceListRequest{RootID: tc.root, Path: tc.path, Kind: tc.kind, Limit: 1}
		if tc.expired {
			req.GrantID = expired
		}
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(controls, "list.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		scan.Scope.MaxDepth = max(1, tc.depth)
		if _, err = w.Scan(t.Context(), scan); err != nil {
			if got := pluginproto.ErrorCode(err); tc.code == "" || got != tc.code {
				t.Fatalf("listing %s %q root=%s: %v", tc.path, tc.kind, tc.root, err)
			}
			continue
		}
		if tc.code != "" {
			t.Fatalf("listing unexpectedly succeeded: %+v", tc)
		}
		data, err = os.ReadFile(filepath.Join(controls, "listed.json"))
		if err != nil {
			t.Fatal(err)
		}
		var listed struct {
			Grant string
			Pages []resource.Page
		}
		if err := json.Unmarshal(data, &listed); err != nil {
			t.Fatal(err)
		}
		expired = listed.Grant
		var names []string
		for _, page := range listed.Pages {
			for _, entry := range page.Entries {
				names = append(names, entry.Name)
				if entry.Kind == "file" && (entry.SizeBytes == nil || *entry.SizeBytes != 6) || entry.Kind == "directory" && entry.SizeBytes != nil {
					t.Fatalf("invalid entry metadata: %+v", entry)
				}
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, tc.names) {
			t.Fatalf("listing %s %q got %v want %v", tc.path, tc.kind, names, tc.names)
		}
	}
}
