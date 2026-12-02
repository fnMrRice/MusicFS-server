package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestCDDirectoryBindingUsesCurrentLocalReaderMapping(t *testing.T) {
	const target = "resource://archive"
	other := t.TempDir()
	doc, _ := directoryDocument(t, cdalbum.PluginID, fmt.Sprintf("resourceLocations: [{id: archive, protocol: file, root: %q}]\n", filepath.ToSlash(other)))
	c := doc.Config
	i := c.Plugins[0].Instances[0]
	if len(config.AllowedDirectories(i)) != 0 {
		t.Fatal("CD inherited an unrelated deployed location")
	}
	options := config.NewPluginOptionFiles(c)
	if err := options.Register((local.Plugin{}).Identity()); err != nil {
		t.Fatal(err)
	}
	var revision int64
	set := func(path string) {
		t.Helper()
		record, err := options.PutPluginSettings(t.Context(), domain.LibraryScope, local.PluginID, revision, settings.Values{
			"readRoots": []pluginproto.DirectoryRoot{{ID: "archive", Path: path}},
		})
		if err != nil {
			t.Fatal(err)
		}
		revision = record.Revision
	}
	root := t.TempDir()
	set(root)
	if !slices.Equal(config.AllowedDirectories(i), []string{target}) {
		t.Fatal("CD did not use the configured reader roots")
	}
	binding, err := config.BindDirectory(i, target)
	if err != nil || binding.Location.Root != root || binding.OpenLocal == nil {
		t.Fatalf("expected the reader's mapping: %+v %v", binding, err)
	}
	if path, err := c.LocalResourcePath(cdalbum.PluginID, target); err != nil || path != root {
		t.Fatalf("maintenance resolved %q, expected %q: %v", path, root, err)
	}
	c.Plugins[0].Instances[0].Config.MusicRoots = []config.MusicRoot{{ID: "disc", Name: "Disc", Path: target}}
	c.WriteBack.Roots = []config.WriteBackRoot{{InstanceID: i.InstanceID, RootID: "disc", Fields: []string{"lyrics"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "writeBack") {
		t.Fatalf("readable CD root should reject writeback: %v", err)
	}
	set(other)
	if handle, err := binding.OpenLocal(); err == nil {
		handle.Close()
		t.Fatal("an old CD binding followed a changed mapping")
	}
	current, err := config.BindDirectory(i, target)
	if err != nil || current.Location.Root != other {
		t.Fatalf("a new binding missed the updated mapping: %+v %v", current, err)
	}
	if err := os.Remove(filepath.Join(c.DataRoot, "plugin-config", local.PluginID+".yaml")); err != nil {
		t.Fatal(err)
	}
	if len(config.AllowedDirectories(i)) != 0 {
		t.Fatal("CD fell back to a deployment location after revocation")
	}
}

func TestCDRejectsIndependentDirectoryGrants(t *testing.T) {
	doc, overrides := directoryDocument(t, cdalbum.PluginID, "")
	for _, stale := range []string{"permissions: {readDirectories: []}", "fileAccess: {readRoots: [archive]}", "fileAccess: {writeRoots: [archive]}"} {
		if _, err := config.ParseDocument(append(slices.Clone(doc.Raw), []byte("        "+stale+"\n")...), doc.Path, overrides); err == nil {
			t.Fatalf("accepted independent CD grant %s", stale)
		}
	}
}
