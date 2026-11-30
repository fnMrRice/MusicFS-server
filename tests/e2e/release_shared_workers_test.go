package e2e_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	_ "github.com/fnMrRice/MusicFS-server/src/storage/rpcbackend"
)

func TestActualInstallationSharedStorageAndUnavailableDSP(t *testing.T) {
	bundle := os.Getenv("MUSICFS_RELEASE_ROOT")
	if bundle == "" {
		t.Skip("set MUSICFS_RELEASE_ROOT to a completed installation bundle")
	}
	installed := copyInstallation(t, bundle)
	cfg, err := config.Load(filepath.Join(installed, "configs", "server.example.yaml"), map[string]string{
		"ACCESS_TOKEN": "release-worker-validation-credential-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertInstallationPersistence(t, installed, cfg)
	// 默认配置使用内置后端；这里显式选择包内兼容程序，单独验收外部协议。
	program := "musicfs-plugins"
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	executable := filepath.Join(installed, "bin", program)
	raw, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	checksum := hex.EncodeToString(digest[:])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Run("storage-sqlite", func(t *testing.T) {
		store, err := storage.Open(ctx, "plugin", storage.Options{
			DataRoot: t.TempDir(), Executable: executable, Args: []string{"--plugin", "storage-sqlite"}, SHA256: checksum,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		const key = "installation-storage-roundtrip"
		payload := []byte("stored result")
		if err := store.SaveResult(ctx, domain.LibraryScope, "release-test", key, "digest", payload); err != nil {
			t.Fatal(err)
		}
		got, err := store.Result(ctx, domain.LibraryScope, "release-test", key, "digest")
		if err != nil || string(got) != string(payload) {
			t.Fatalf("packaged storage did not persist the result: %q: %v", got, err)
		}
	})
	t.Run("removed-dsp-gain", func(t *testing.T) {
		out, err := exec.CommandContext(ctx, executable, "--plugin", "dsp-gain").CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "Unsupported plugin role") {
			t.Fatalf("removed DSP role was not rejected: %v: %s", err, out)
		}
	})
}
