package config

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"strings"

	pgoptions "github.com/fnMrRice/MusicFS-server/plugins/database/postgres/options"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
	"github.com/fnMrRice/MusicFS-server/src/playback/audio/dspworker"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
)

// StorageConfig is deployment authority, available before any database is opened.
type StorageConfig struct {
	Execution  string            `yaml:"execution,omitempty" json:"-"`
	Backend    string            `yaml:"backend,omitempty" json:"backend,omitempty"`
	Options    map[string]string `yaml:"options,omitempty" json:"-"`
	Executable string            `yaml:"executable,omitempty" json:"-"`
	SHA256     string            `yaml:"sha256,omitempty" json:"-"`
	Args       []string          `yaml:"args,omitempty" json:"-"`
}

// AudioDSPConfig 仅用于读取旧备份清单。
type AudioDSPConfig struct {
	Enabled bool               `yaml:"enabled,omitempty" json:"enabled"`
	Chain   []audio.NodeSpec   `yaml:"chain,omitempty" json:"chain,omitempty"`
	Plugins []dspworker.Config `yaml:"plugins,omitempty" json:"-"`
}

func PluginDatabaseBackend(c Config) plugindb.BackendConfig {
	name := c.Storage.Backend
	if name == "" {
		name = "sqlite"
	}
	return plugindb.BackendConfig{Name: name, DataRoot: c.DataRoot, Options: maps.Clone(c.Storage.Options), Executable: c.Storage.Executable,
		SHA256: c.Storage.SHA256, Args: append([]string(nil), c.Storage.Args...)}
}

// SameStartupSettings 阻止重载后的部署设置与正在使用的数据库和日志目录 混用。
func SameStartupSettings(a, b Config) bool {
	if a.Storage.Backend == "" {
		a.Storage.Backend = "sqlite"
	}
	if b.Storage.Backend == "" {
		b.Storage.Backend = "sqlite"
	}
	return a.DataRoot == b.DataRoot && a.MediaRoot == b.MediaRoot && a.CacheRoot == b.CacheRoot &&
		samePluginAuthorities(a.Plugins, b.Plugins) &&
		reflect.DeepEqual(a.ResourceLocations, b.ResourceLocations) &&
		reflect.DeepEqual(a.Storage, b.Storage) &&
		reflect.DeepEqual(a.Logging.normalized(a.DataRoot), b.Logging.normalized(b.DataRoot))
}

func (s StorageConfig) Validate() error {
	if s.Backend == "plugin" || s.Execution != "" || s.Executable != "" || s.SHA256 != "" || len(s.Args) != 0 {
		return fmt.Errorf("storage requires a trusted registered database driver")
	}
	if s.Backend != "" && !regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`).MatchString(s.Backend) {
		return fmt.Errorf("invalid storage backend identifier")
	}
	if len(s.Options) > 32 {
		return fmt.Errorf("too many storage options")
	}
	for key, value := range s.Options {
		if !validConfigID(key) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return fmt.Errorf("invalid storage option")
		}
	}
	if s.Backend == "postgres" {
		if _, err := pgoptions.Parse(s.Options); err != nil {
			return err
		}
	}
	return nil
}

func storageShape() fieldShape {
	return mappingShape(map[string]fieldShape{
		"backend": stringShape, "options": {tag: "!!map", values: &stringShape},
	})
}
