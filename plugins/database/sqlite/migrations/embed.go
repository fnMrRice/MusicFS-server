// Package migrations 提供 SQLite 主库的版本化 SQL。
package migrations

import (
	"embed"
	"io/fs"

	"github.com/fnMrRice/MusicFS-server/plugins/database/migrationfiles"
)

//go:embed *.sql
var Files embed.FS

type Migration = migrationfiles.Migration

func Load() ([]Migration, error) { return LoadFrom(Files) }

// LoadFrom 供发布工具从磁盘读取目标仓库的迁移版本。
func LoadFrom(files fs.FS) ([]Migration, error) { return migrationfiles.LoadFrom(files) }
