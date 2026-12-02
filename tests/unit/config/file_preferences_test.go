package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

func TestInvalidFilePreferenceEditsPreserveSavedDirectories(t *testing.T) {
	base := t.TempDir()
	c := config.Config{DataRoot: filepath.Join(base, "data"), SourcePath: filepath.Join(base, "deploy", "server.yaml")}
	files := config.NewPluginOptionFiles(c)
	if err := files.Register((local.Plugin{}).Identity()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.DataRoot, "plugin-config", local.PluginID+".yaml")
	roots := func(id, path string) []pluginproto.DirectoryRoot {
		return []pluginproto.DirectoryRoot{{ID: id, Path: path}}
	}
	accepted := roots("library", filepath.Join(base, "music"))
	if _, err := files.PutPluginSettings(t.Context(), "admin", local.PluginID, 0, settings.Values{"readRoots": accepted, "writeRoots": accepted}); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		value settings.Values
	}{
		{"reserved ID", settings.Values{"readRoots": roots("serverConfig", filepath.Join(base, "music"))}},
		{"relative path", settings.Values{"writeRoots": roots("output", "exports")}},
		{"protected database", settings.Values{"readRoots": roots("private", c.DataRoot)}},
		{"deployment directory", settings.Values{"writeRoots": roots("private", filepath.Dir(c.SourcePath))}},
		{"conflicting access", settings.Values{"readRoots": accepted, "writeRoots": roots("library", filepath.Join(base, "elsewhere"))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := files.PutPluginSettings(t.Context(), "admin", local.PluginID, 1, tc.value); err == nil {
				t.Fatal("accepted invalid directory edit")
			}
			raw, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, stored) {
				t.Fatal("invalid update changed the saved file", err)
			}
		})
	}
}
