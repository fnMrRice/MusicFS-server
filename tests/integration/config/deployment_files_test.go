package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
)

func TestPluginDeploymentOwnershipAndRestart(t *testing.T) {
	path, journal := prepare(t)
	dir := filepath.Join(filepath.Dir(path), "data", "plugin-config")
	file := filepath.Join(dir, "musicfs.resource.nas.yaml")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("locations: [{id: archive, protocol: nfs, host: nas.example, root: /exports/music}]\n")
	store := open(t, path, journal)
	locations := store.Current().ResourceLocations
	if len(locations) != 1 || locations[0].ID != "archive" || locations[0].UID != 65534 {
		t.Fatalf("invalid NAS location: %+v", locations)
	}
	host, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c := change(store, "rename-instance")
	c.InstanceID = ncmDefaultInstanceID
	name := "Renamed source"
	c.Settings = &config.InstanceSettings{Name: &name}
	if _, err := store.SetEnabled(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	newHost, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(host, newHost) {
		t.Fatal("instance edit rewrote host YAML", err)
	}
	if got := open(t, path, journal).Current().Plugins[0].Instances[0].Name; got != name {
		t.Fatal("instance edit lost on restart", got)
	}
	write("locations: [{id: archive, protocol: ftp, host: ftp.example, root: /music}]\n")
	if !store.Snapshot().DiskChanged {
		t.Fatal("provider edit was not detected")
	}
	if _, err := config.Load(path, nil); err == nil || !strings.Contains(err.Error(), "does not provide protocol") {
		t.Fatalf("wrong owner accepted: %v", err)
	}
	write("locations: []\n")
	for _, invalid := range []string{"resourceLocations: []\n", "plugins: [{pluginId: musicfs.plugin.decoder.ncm, instances: []}]\n"} {
		if _, err := config.ParseDocument([]byte("configVersion: 1\n"+invalid), path, nil); err == nil {
			t.Fatalf("accepted host plugin settings: %s", invalid)
		}
	}
}

func TestEnabledArtifactRequiredEvenWithDisabledInstances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins", "musicfs.plugin.source.localfiles.wasm")
	c := config.Config{Plugins: []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Executable: path, Instances: []config.Instance{{Enabled: false}}}}}
	err := c.ValidateStartupArtifacts()
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), c.Plugins[0].PluginID) {
		t.Fatalf("missing enabled artifact: %v", err)
	}
	c.Plugins[0].Enabled = false
	if err := c.ValidateStartupArtifacts(); err != nil {
		t.Fatal(err)
	}
}
