package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
)

func TestReleaseProvidesOneImplementationPerPlugin(t *testing.T) {
	b := builder{}
	if !slices.Equal(b.programNames(), []string{"musicfs", localWasm}) {
		t.Fatalf("unexpected release artifacts: %v", b.programNames())
	}
	seen := map[string]component{}
	for _, c := range components() {
		if c.PluginID == "" {
			continue
		}
		if _, duplicate := seen[c.PluginID]; duplicate {
			t.Fatalf("duplicate plugin implementation: %s", c.PluginID)
		}
		seen[c.PluginID] = c
		if c.Version != bundledplugin.Version(c.PluginID) || !slices.Contains(b.programNames(), c.Program) {
			t.Fatalf("invalid release component: %+v", c)
		}
		if c.PluginID == "musicfs.plugin.source.localfiles" {
			if c.Execution != "sandbox" || c.Program != localWasm {
				t.Fatalf("invalid sandbox: %+v", c)
			}
		} else if c.Execution != "native" || c.Program != "musicfs" {
			t.Fatalf("invalid native component: %+v", c)
		}
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "sdk", "bundledplugin", "releases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct{ Plugins map[string]json.RawMessage }
	if err = json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for id := range catalog.Plugins {
		if strings.HasPrefix(id, "musicfs.dsp.") || id == "musicfs.plugin.decoder.channelmix" {
			continue
		}
		if _, ok := seen[id]; !ok {
			t.Errorf("release omits plugin %s", id)
		}
	}
	for _, id := range []string{"musicfs.plugin.storage.sqlite", "musicfs.plugin.storage.postgres"} {
		if c := seen[id]; !c.Required || c.Execution != "native" {
			t.Errorf("database plugin must be required and native: %s", id)
		}
	}
	for _, capability := range []string{contenttype.ViewWorkList, contenttype.ViewWorkDetail, "library.scan", "library.packages"} {
		if !slices.Contains(seen[cdalbum.PluginID].Capabilities, capability) {
			t.Errorf("missing CD capability %s", capability)
		}
	}
	t.Setenv("GOWORK", "/untrusted/go.work")
	got := targetEnvironment("windows", "amd64")
	if !slices.Contains(got, "GOWORK=off") || slices.Contains(got, "GOWORK=/untrusted/go.work") {
		t.Fatal("release must build modules independently of the caller's workspace")
	}
}
