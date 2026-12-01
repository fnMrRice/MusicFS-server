package plugins_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
)

func TestBuiltinOnlineInstancesRejectExecutableOverrides(t *testing.T) {
	programs := map[string]string{}
	workers := []*pluginhost.OnlineWorker{}
	for _, role := range []string{"netease", "qqmusic", "applemusic"} {
		path := onlineBinary(t, "github.com/fnMrRice/MusicFS-server/plugins/source/online/cmd/musicfs-plugin-"+role, role+" plugin with spaces")
		programs[role] = path
		cfg := onlineConfig(t, "", role)
		workers = append(workers, onlineStart(t, cfg))
	}
	if err := workers[0].Close(); err != nil {
		t.Fatal(err)
	}
	// 关闭一个在线来源后，其余平台的实例仍可工作。
	for _, w := range workers[1:] {
		select {
		case <-w.Done():
			t.Fatal("closing one role terminated another role")
		default:
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cfg := onlineConfig(t, "", "netease")
	var err error
	cfg.ApprovedWorker, err = os.ReadFile(programs["qqmusic"])
	if err != nil {
		t.Fatal(err)
	}
	cfg.SHA256 = fmt.Sprintf("%x", sha256.Sum256(cfg.ApprovedWorker))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if w, err := pluginhost.StartOnline(ctx, cfg); err == nil {
		w.Close()
		t.Fatal("accepted a different platform role")
	}
	for _, standalone := range programs {
		cmd := exec.CommandContext(ctx, standalone, "--plugin", "netease")
		stdout, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || len(stdout) != 0 {
			t.Fatalf("standalone plugin accepted role arguments: %q, %v", stdout, err)
		}
	}
}
