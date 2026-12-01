package config

import (
	"errors"
	"path/filepath"

	sqliteoptions "github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
)

// DatabaseFiles 列出指定配置会用到的私有文件，供目录授权和离线备份共用。
func (c Config) DatabaseFiles(backend string, options map[string]string) ([]string, error) {
	var files []string
	switch backend {
	case "", "sqlite":
		main, state, err := sqliteoptions.Paths(c.DataRoot, options)
		if err != nil {
			return nil, err
		}
		for _, path := range []string{main, state} {
			files = append(files, sqliteoptions.Files(path)...)
		}
	case "postgres":
		for _, key := range []string{"passwordFile", "sslRootCert"} {
			if path := options[key]; path != "" {
				files = append(files, path)
			}
		}
	}
	return files, nil
}

func (c Config) privateDatabaseFiles() ([]string, error) {
	active, err := c.DatabaseFiles(c.Storage.Backend, c.Storage.Options)
	return append(active, c.idleDatabaseFiles...), err
}

// validateStorageLocations 先校验数据库与可共享位置，确保预加载和运行时使用相同边界。
func (c Config) validateStorageLocations(roots []string) ([]string, error) {
	active, err := c.DatabaseFiles(c.Storage.Backend, c.Storage.Options)
	if err != nil {
		return nil, err
	}
	if err := c.validateDatabaseFiles(active); err != nil {
		return nil, err
	}
	roots = append(roots, active...)
	roots = append(roots, c.idleDatabaseFiles...)
	return roots, c.validateLocations(roots)
}

// 切换后端后，已配置的另一套库和凭据仍属于私有文件。此处只读声明，不打开连接。
func (c *Config) captureIdleDatabaseFiles() {
	c.idleDatabaseFiles = nil
	for _, backend := range []string{"sqlite", "postgres"} {
		if backend == c.Storage.Backend || backend == "sqlite" && c.Storage.Backend == "" {
			continue
		}
		values, err := c.DatabaseOptions(backend)
		if err != nil {
			continue
		}
		files, err := c.DatabaseFiles(backend, values)
		if err == nil {
			c.idleDatabaseFiles = append(c.idleDatabaseFiles, files...)
		}
	}
}

func databaseFilesOverlap(files, reserved []string) bool {
	for _, file := range files {
		for _, path := range reserved {
			if path != "" && overlaps(path, file) {
				return true
			}
		}
	}
	return false
}

func (c Config) validateDatabaseFiles(active []string) error {
	if c.Storage.Backend == "" || c.Storage.Backend == "sqlite" {
		if databaseFilesOverlap(active, []string{filepath.Join(c.DataRoot, "plugin-config"), c.SourcePath, c.TLSCert, c.TLSKey}) {
			return errors.New("SQLite database files overlap server configuration or credentials")
		}
	}
	public := []string{c.MediaRoot, c.CacheRoot, c.WebRoot, c.Logging.Directory}
	if databaseFilesOverlap(active, public) || databaseFilesOverlap(c.idleDatabaseFiles, public) {
		return errors.New("database files overlap a reserved server path")
	}
	return nil
}
