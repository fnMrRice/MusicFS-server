package sqlite

import (
	"context"
	"math"
	"os"

	sqliteoptions "github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/state"
	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

var _ storage.Backend = (*Store)(nil)
var _ storage.Maintenance = (*Store)(nil)

func init() {
	if err := storage.Register(Driver()); err != nil {
		panic(err)
	}
}

func Driver() storage.Driver {
	return storage.Driver{
		Name: "sqlite", Identity: sqliteoptions.Identity(), Version: storage.ContractVersion, PluginVersion: bundledplugin.SQLiteVersion,
		SnapshotName: "db.sqlite", RestoredName: "musicfs.sqlite",
		Open: func(ctx context.Context, options storage.Options) (storage.Backend, error) {
			store, err := openConfigured(ctx, options, false)
			if err != nil {
				return nil, err
			}
			return store, nil
		},
		OpenMaintenance: func(ctx context.Context, options storage.Options) (storage.Maintenance, error) {
			store, err := openConfigured(ctx, options, true)
			if err != nil {
				return nil, err
			}
			return store, nil
		},
		BackupSchemaVersion: BackupSchemaVersion,
		InspectBackup:       InspectBackup,
		OpenPluginState: func(ctx context.Context, cfg plugindb.BackendConfig, path, plugin, instance string) (plugindb.Backend, error) {
			path, err := statePath(cfg, path)
			if err != nil {
				return nil, err
			}
			return state.Open(ctx, path, plugin, instance)
		},
		ReadPluginState: func(ctx context.Context, cfg plugindb.BackendConfig, path, plugin, instance, key string) (pluginproto.StateValue, error) {
			path, err := statePath(cfg, path)
			if err != nil {
				return pluginproto.StateValue{}, err
			}
			// 配置预读不创建数据库；文件不存在表示该实例尚无保存状态。
			if _, err := os.Stat(path); os.IsNotExist(err) {
				return pluginproto.StateValue{}, nil
			} else if err != nil {
				return pluginproto.StateValue{}, err
			}
			return state.Read(ctx, path, plugin, instance, key)
		},
	}
}

func openConfigured(ctx context.Context, options storage.Options, maintenance bool) (*Store, error) {
	if options.Executable != "" || len(options.Args) != 0 || options.SHA256 != "" {
		return nil, domain.Fail("INVALID_ARGUMENT", "SQLite storage does not accept an executable")
	}
	main, private, err := sqliteoptions.Paths(options.DataRoot, options.Values)
	if err != nil {
		return nil, domain.Fail("INVALID_ARGUMENT", err.Error())
	}
	open := Open
	if maintenance {
		if _, err := os.Stat(main); err != nil {
			return nil, domain.Fail("INVALID_ARGUMENT", "An existing regular database is required")
		}
		open = OpenMaintenance
	}
	release, err := lockDatabases(main, private)
	if err != nil {
		return nil, err
	}
	store, err := open(ctx, main)
	if err != nil {
		release()
		return nil, err
	}
	store.release = release
	if !maintenance {
		if err := store.MigratePluginInstanceIDs(ctx); err != nil {
			store.Close()
			return nil, err
		}
	}
	return store, nil
}

func statePath(cfg plugindb.BackendConfig, path string) (string, error) {
	if len(cfg.Options) == 0 {
		return path, nil
	}
	_, configured, err := sqliteoptions.Paths(cfg.DataRoot, cfg.Options)
	return configured, err
}

func (s *Store) DatabaseSize(ctx context.Context) (int64, error) {
	var pages, size int64
	if err := s.DB.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return 0, err
	}
	if err := s.DB.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
		return 0, err
	}
	if pages < 0 || size < 1 || pages > math.MaxInt64/size {
		return 0, domain.Fail("RATE_LIMITED", "Database size exceeds the supported limit")
	}
	return pages * size, nil
}
