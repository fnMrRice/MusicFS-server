package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	pgoptions "github.com/fnMrRice/MusicFS-server/plugins/database/postgres/options"
	sqliteoptions "github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
)

func databaseIdentity(backend string) *pluginproto.PluginIdentity {
	if id := plugindb.Identity(backend); id != nil {
		return id
	}
	// 离线解析部署配置时也可校验随包发布的数据库声明，无需打开驱动。
	switch backend {
	case "", "sqlite":
		return sqliteoptions.Identity()
	case "postgres":
		return pgoptions.Identity()
	default:
		return nil
	}
}

// DatabaseOptions 读取一个驱动声明的具体值。缺少文件时使用默认值，仅读取操作不会建立目录或连接。
func (c Config) DatabaseOptions(backend string) (map[string]string, error) {
	id := databaseIdentity(backend)
	if id == nil {
		return nil, errors.New("storage backend is not registered")
	}
	files := NewPluginOptionFiles(c.DataRoot)
	info, err := os.Lstat(files.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) || err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return nil, errors.New("invalid database plugin settings directory")
	}
	path := files.path(id.ID)
	doc, _, err := readOptions(path, id)
	if errors.Is(err, os.ErrNotExist) {
		err = doc.normalize(id)
	}
	if err != nil {
		// YAML 错误可能包含用户输入的凭据。错误信息仅返回可信的配置文件名。
		return nil, fmt.Errorf("invalid database plugin settings in %s", path)
	}
	out := make(map[string]string)
	maps.Copy(doc.Configuration, doc.Preference)
	for key, value := range doc.Configuration {
		if s, ok := value.(string); ok {
			out[key] = s
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("invalid database plugin setting %s in %s", key, path)
		}
		out[key] = string(encoded)
	}
	switch backend {
	case "", "sqlite":
		main, state, err := sqliteoptions.Paths(c.DataRoot, out)
		if err != nil {
			return nil, fmt.Errorf("invalid database plugin settings in %s: %w", path, err)
		}
		out["path"], out["statePath"] = main, state
	case "postgres":
		for _, key := range []string{"passwordEnv", "passwordFile", "sslRootCert"} {
			if out[key] == "" {
				delete(out, key)
			}
		}
		for _, key := range []string{"passwordFile", "sslRootCert"} {
			if p := out[key]; p != "" && !filepath.IsAbs(p) {
				if filepath.VolumeName(p) != "" || os.IsPathSeparator(p[0]) {
					return nil, fmt.Errorf("ambiguous PostgreSQL %s path in %s", key, path)
				}
				out[key] = filepath.Join(files.dir, p)
			}
		}
	}
	return out, nil
}

// ResolveDatabaseOptions 在预加载插件状态和打开主库之前固定所选实现及其配置。
func (c *Config) ResolveDatabaseOptions() error {
	if c.Storage.Backend == "" {
		c.Storage.Backend = "sqlite"
	}
	values, err := c.DatabaseOptions(c.Storage.Backend)
	if err != nil {
		return err
	}
	if c.SourcePath != "" && c.Storage.Options != nil && !maps.Equal(c.Storage.Options, values) {
		return errors.New("database plugin settings changed during startup; restart is required")
	}
	c.Storage.Options = values
	if err := c.Storage.Validate(); err != nil {
		id := databaseIdentity(c.Storage.Backend)
		return fmt.Errorf("invalid database plugin settings in %s: %w", NewPluginOptionFiles(c.DataRoot).path(id.ID), err)
	}
	c.captureIdleDatabaseFiles()
	return nil
}
