package e2e_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestLocalFilesWasmThroughServer(t *testing.T) {
	module := filepath.Join(t.TempDir(), "localfiles.wasm")
	cmd := exec.Command("go", "build", "-o", module, "./plugins/source/localfiles/cmd/musicfs-plugin-local")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	binary, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	music := t.TempDir()
	wave, err := os.ReadFile(filepath.Join("..", "testdata", "audio", "markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "wasm.wav"), wave, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, base := yamlServiceConfig(t)
	testkit.SetLocalMusicDirectories(t, cfg.DataRoot, map[string]string{"music": music}, nil)
	const instance = "b1548e96-3081-5c9c-8376-bf290e369d51"
	cfg.Plugins = []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Executable: module, SHA256: fmt.Sprintf("%x", sha256.Sum256(binary)), Enabled: true,
		Instances: []config.Instance{{InstanceID: instance, Enabled: true, Config: config.InstanceConfig{MusicRoots: []config.MusicRoot{{ID: "music", Name: "Music", Path: "local://music"}}}}}}}
	disableLocalLyricsImport(&cfg)
	startNCMServer(t, cfg, base)
	// 来源已加载。替换原制品后，扫描仍运行已核准字节，并通过授权根读取数据。
	if err := os.WriteFile(module, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	tracks := scanNCM(t, login(t, base, cfg.AccessToken))
	if got := tracks["wasm.wav"]; len(tracks) != 1 || got.ProviderID != instance {
		t.Fatalf("unexpected result from sandboxed Local Files: %+v", tracks)
	}
}
