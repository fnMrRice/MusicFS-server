package testkit

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
)

var localFilesModule = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "musicfs-localfiles-wasm-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "localfiles.wasm")
	defer os.Remove(path)
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", path, "./plugins/source/localfiles/cmd/musicfs-plugin-local")
	cmd.Dir = RepositoryRoot()
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build Local Files: %w: %s", err, out)
	}
	return os.ReadFile(path)
})

// LocalFilesArtifact 提供同次测试编译出的模块和摘要。
func LocalFilesArtifact(t testing.TB) ([]byte, string) {
	t.Helper()
	image, err := localFilesModule()
	if err != nil {
		t.Fatal(err)
	}
	return image, fmt.Sprintf("%x", sha256.Sum256(image))
}

// InstallLocalFilesArtifact 把真实模块写入独立的测试部署目录。
func InstallLocalFilesArtifact(t testing.TB) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "musicfs.plugin.source.localfiles.wasm")
	image, digest := LocalFilesArtifact(t)
	if err := os.WriteFile(path, image, 0600); err != nil {
		t.Fatal(err)
	}
	return path, digest
}

// LocalFilesConfig 使用实际随包沙箱实现，并沿正常启动路径验证摘要。
func LocalFilesConfig(t testing.TB, cfg pluginhost.Config) pluginhost.Config {
	t.Helper()
	cfg.PluginID = "musicfs.plugin.source.localfiles"
	cfg.Artifact, cfg.SHA256 = LocalFilesArtifact(t)
	return cfg
}

func StartLocalFiles(t testing.TB, ctx context.Context, cfg pluginhost.Config) (*pluginhost.Worker, error) {
	t.Helper()
	return pluginhost.Start(ctx, LocalFilesConfig(t, cfg))
}
