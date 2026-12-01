package plugins_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	_ "github.com/fnMrRice/MusicFS-server/src/storage/rpcbackend"
)

func TestUnifiedDatabaseAndOnlineProcessesRemainIndependent(t *testing.T) {
	path := onlineBinary(t, "./tests/testapps/unified-worker", "unified plugins")
	cfg := onlineConfig(t, "", online.Netease)
	binary, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := storage.Open(ctx, "plugin", storage.Options{
		DataRoot: t.TempDir(), Executable: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(binary)),
		Args: []string{"--plugin", "storage-sqlite"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	source := onlineStart(t, cfg)
	if err = source.Close(); err != nil {
		t.Fatal(err)
	}

	if err = store.SaveResult(ctx, "admin", "test", "check", "digest", []byte("saved")); err != nil {
		t.Fatal("online shutdown affected the database", err)
	}
	if saved, err := store.Result(ctx, "admin", "test", "check", "digest"); err != nil || string(saved) != "saved" {
		t.Fatal("unified database did not persist the operation", saved, err)
	}
}
