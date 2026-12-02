package e2e_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
)

// 验证发行组件目录以及在线插件的原生声明和握手。
func TestActualInstallationOnlineProgramsAndModules(t *testing.T) {
	bundle := os.Getenv("MUSICFS_RELEASE_ROOT")
	if bundle == "" {
		t.Skip("set MUSICFS_RELEASE_ROOT to a completed installation bundle")
	}
	installed := copyInstallation(t, bundle)
	cfg, err := config.Load(filepath.Join(installed, "configs", "server.example.yaml"), map[string]string{
		"ACCESS_TOKEN": "release-online-validation-credential-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertInstallationPersistence(t, installed, cfg)
	count := 0
	for _, plugin := range cfg.Plugins {
		platform := config.OnlinePlatform(plugin.PluginID)
		if platform == "" {
			continue
		}
		count++
		if !plugin.InProcess() || len(plugin.Instances) != 1 || !plugin.CanStart(plugin.Instances[0]) {
			t.Fatalf("packaged online provider is not configured as builtin: %+v", plugin)
		}
		assertPackagedOnlineWorker(t, plugin)
	}
	if count != 4 {
		t.Fatalf("packaged online provider count = %d, want 4", count)
	}
	raw, err := os.ReadFile(filepath.Join(installed, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Programs   []string
		Modules    []struct{ Path, Directory string }
		Components []struct {
			Program, Execution string
			Args               []string
		}
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Modules) != 4 {
		t.Fatal("release manifest does not account for all source modules")
	}
	if len(manifest.Programs) != 2 {
		t.Fatalf("installation has neither default nor split program catalog: %v", manifest.Programs)
	}
	binaries, err := os.ReadDir(filepath.Join(installed, "bin"))
	if err != nil || len(binaries) != 1 {
		t.Fatalf("binary directory does not match the release program catalog: %v", err)
	}
	for _, program := range manifest.Programs {
		name := program
		if runtime.GOOS == "windows" && program == "musicfs" {
			name += ".exe"
		}
		path := filepath.Join(installed, name)
		if program == "musicfs" {
			path = filepath.Join(installed, "bin", name)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatalf("packaged program is not a nonempty regular file: %s: %v", program, err)
		}
	}
	sandboxed := 0
	for _, component := range manifest.Components {
		if component.Execution == "sandbox" {
			sandboxed++
			if component.Program != "plugins/musicfs.plugin.source.localfiles.wasm" {
				t.Fatal("unexpected sandbox artifact")
			}
		} else if component.Program != "musicfs" {
			t.Fatal("unexpected native executable")
		}
	}
	if sandboxed != 1 {
		t.Fatal("missing or duplicated sandbox implementation")
	}
	for _, module := range manifest.Modules {
		if _, err := os.Stat(filepath.Join(installed, module.Directory, "go.mod")); err != nil {
			t.Fatalf("source module manifest is missing: %s: %v", module.Path, err)
		}
	}
}

func assertPackagedOnlineWorker(t *testing.T, plugin config.Plugin) {
	t.Helper()
	platform := config.OnlinePlatform(plugin.PluginID)
	worker, err := pluginhost.StartOnline(context.Background(), pluginhost.OnlineConfig{
		StateDir: t.TempDir(),
		Platform: platform, UserID: domain.LibraryScope,
		InstanceID: plugin.Instances[0].InstanceID, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("packaged %s worker did not handshake: %v", platform, err)
	}
	descriptor := worker.Descriptor()
	closeErr := worker.Close()
	if descriptor.Platform != platform || descriptor.Validate(platform) != nil || closeErr != nil {
		t.Fatalf("packaged %s worker descriptor or cleanup failed: %v", platform, closeErr)
	}
}
