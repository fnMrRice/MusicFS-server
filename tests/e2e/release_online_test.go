package e2e_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// 验证发行配置及显式外部兼容入口，不重新构建程序，也不访问真实平台。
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
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	compatibility := filepath.Join(installed, "bin", "musicfs-plugins"+suffix)
	for _, plugin := range cfg.Plugins {
		platform := config.OnlinePlatform(plugin.PluginID)
		if platform == "" {
			continue
		}
		count++
		if !plugin.InProcess() || len(plugin.Instances) != 1 || !plugin.CanStart(plugin.Instances[0]) {
			t.Fatalf("packaged online provider is not configured as builtin: %+v", plugin)
		}
		t.Run(platform+"/external-compatibility", func(t *testing.T) {
			assertPackagedOnlineWorker(t, plugin, compatibility, []string{"--plugin", platform})
		})
		for _, alternative := range []struct {
			name string
			args []string
		}{{"musicfs-plugin-" + platform, nil}, {"musicfs-plugin-online", []string{"--plugin", platform}}} {
			path := filepath.Join(installed, "bin", alternative.name+suffix)
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			} else if err != nil {
				t.Fatal(err)
			}
			t.Run(platform+"/"+alternative.name, func(t *testing.T) {
				assertPackagedOnlineWorker(t, plugin, path, alternative.args)
			})
		}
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
	if len(manifest.Modules) != 3 {
		t.Fatal("release manifest does not account for all three source modules")
	}
	if len(manifest.Programs) != 2 && len(manifest.Programs) != 8 {
		t.Fatalf("installation has neither default nor split program catalog: %v", manifest.Programs)
	}
	binaries, err := os.ReadDir(filepath.Join(installed, "bin"))
	if err != nil || len(binaries) != len(manifest.Programs) {
		t.Fatalf("binary directory does not match the release program catalog: %v", err)
	}
	for _, program := range manifest.Programs {
		name := program
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		info, err := os.Stat(filepath.Join(installed, "bin", name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatalf("packaged program is not a nonempty regular file: %s: %v", program, err)
		}
	}
	roles := map[string]bool{}
	builtinCount := 0
	for _, component := range manifest.Components {
		if component.Execution == "builtin" {
			if component.Program != "musicfs" || len(component.Args) != 0 {
				t.Fatal("builtin release component depends on a separate program")
			}
			builtinCount++
		}
		if component.Program != "musicfs-plugins" {
			continue
		}
		if len(component.Args) != 2 || component.Args[0] != "--plugin" || roles[component.Args[1]] {
			t.Fatalf("invalid or duplicated shared role: %+v", component)
		}
		roles[component.Args[1]] = true
	}
	if len(roles) != 10 || !roles["cdrip"] {
		t.Fatalf("expected ten shared roles including the CD album directory worker, got %v", roles)
	}
	if builtinCount <= len(roles) {
		t.Fatalf("bundle omits in-process plugins: %d builtins, %d shared roles", builtinCount, len(roles))
	}
	for _, module := range manifest.Modules {
		if _, err := os.Stat(filepath.Join(installed, module.Directory, "go.mod")); err != nil {
			t.Fatalf("source module manifest is missing: %s: %v", module.Path, err)
		}
	}
}

func assertPackagedOnlineWorker(t *testing.T, plugin config.Plugin, path string, args []string) {
	t.Helper()
	platform := config.OnlinePlatform(plugin.PluginID)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	worker, err := pluginhost.StartOnline(context.Background(), pluginhost.OnlineConfig{
		Executable: path, Args: args, SHA256: hex.EncodeToString(digest[:]), StateDir: t.TempDir(),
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
