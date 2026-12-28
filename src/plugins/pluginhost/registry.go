package pluginhost

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type Config struct {
	Files               *local.FileService
	Granted             []string
	Values              pluginservices.ValueReader
	PluginID            string
	Unsandboxed         *config.NativeApproval
	Artifact            []byte
	Network             extensionnet.Policy
	Settings            json.RawMessage
	Args                []string
	SHA256              string
	InstanceID          string
	UserID              string
	Roots               []sourceaccess.RootConfig
	StateDir            string
	DatabasePath        string
	DatabaseBackend     plugindb.BackendConfig
	Disabled            bool
	SnapshotIdleTimeout time.Duration
	SnapshotMaxLifetime time.Duration
}

func (c Config) snapshotTimeouts() (time.Duration, time.Duration) {
	idle, lifetime := c.SnapshotIdleTimeout, c.SnapshotMaxLifetime
	if idle == 0 {
		idle = 5 * time.Minute
	}
	if lifetime == 0 {
		lifetime = time.Hour
	}
	return idle, lifetime
}

func (c Config) Validate() error {
	d, known := pluginconfig.Lookup(c.PluginID)
	if !known || d.Directories == pluginconfig.NoDirectories {
		return fmt.Errorf("UNSUPPORTED: plugin has no registered directory capability")
	}
	idle, lifetime := c.snapshotTimeouts()
	if idle <= 0 || lifetime <= 0 || idle > lifetime || lifetime > time.Hour {
		return fmt.Errorf("ACCESS_DENIED: invalid scan snapshot timeouts")
	}
	if c.Disabled {
		return fmt.Errorf("UNSUPPORTED: instance disabled")
	}
	if c.InstanceID == "" || c.UserID == "" || !filepath.IsAbs(c.StateDir) {
		return fmt.Errorf("ACCESS_DENIED: invalid worker configuration")
	}
	switch {
	case d.Execution == "sandbox":
		if c.Unsandboxed != nil || len(c.Args) != 0 || len(c.Artifact) > 16<<20 || !bytes.HasPrefix(c.Artifact, []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
			return fmt.Errorf("ACCESS_DENIED: expected sandboxed WebAssembly artifact")
		}
	case d.ExternalNative:
		if c.Unsandboxed == nil || c.Unsandboxed.PluginID != d.ID || !strings.EqualFold(c.Unsandboxed.SHA256, c.SHA256) || len(c.Artifact) > 128<<20 {
			return fmt.Errorf("ACCESS_DENIED: native artifact approval is required")
		}
	default:
		if c.Unsandboxed != nil || len(c.Args) != 0 || len(c.Artifact) != 0 || c.SHA256 != "" {
			return fmt.Errorf("ACCESS_DENIED: builtin provider cannot use an external artifact")
		}
		return nil
	}
	digest := sha256.Sum256(c.Artifact)
	if len(c.Artifact) == 0 || !strings.EqualFold(hex.EncodeToString(digest[:]), c.SHA256) {
		return fmt.Errorf("ACCESS_DENIED: invalid approved worker artifact")
	}
	return nil
}
