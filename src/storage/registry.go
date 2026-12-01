package storage

import (
	"cmp"
	"context"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sync"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
)

var backendName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

func NewRegistry() *Registry { return &Registry{drivers: map[string]Driver{}} }

var Default = NewRegistry()

func Register(driver Driver) error       { return Default.Register(driver) }
func Lookup(name string) (Driver, error) { return Default.Lookup(name) }
func Drivers() []Driver                  { return Default.Drivers() }
func Open(ctx context.Context, name string, options Options) (Backend, error) {
	return Default.Open(ctx, name, options)
}
func OpenMaintenance(ctx context.Context, name string, options Options) (Maintenance, error) {
	return Default.OpenMaintenance(ctx, name, options)
}

func snapshotName(name string) bool {
	return name != "" && name != "." && filepath.IsLocal(name) && filepath.Base(name) == name
}

// Register only accepts a complete matching contract and never replaces an
// existing implementation. Registration is intended for trusted server modules.
func (r *Registry) Register(driver Driver) error {
	if !backendName.MatchString(driver.Name) || driver.Version != ContractVersion || !pluginproto.ValidPluginVersion(driver.PluginVersion) ||
		!snapshotName(driver.SnapshotName) || !snapshotName(driver.RestoredName) ||
		driver.Open == nil || driver.OpenMaintenance == nil ||
		driver.OpenPluginState == nil || driver.ReadPluginState == nil ||
		driver.BackupSchemaVersion == nil || driver.InspectBackup == nil {
		return domain.Fail("INVALID_ARGUMENT", "Invalid storage backend registration")
	}
	// plugin 是数据库 RPC 传输适配器，不作为独立安装的数据库实现展示。
	if driver.Name != "plugin" {
		if err := driver.Identity.Validate("musicfs.plugin.storage." + driver.Name); err != nil {
			return err
		}
		if driver.Identity.Execution != "native" || !slices.Contains(driver.Identity.Types, "database") {
			return domain.Fail("INVALID_ARGUMENT", "Storage plugins must declare native execution and the database type")
		}
	} else if driver.Identity != nil {
		return domain.Fail("INVALID_ARGUMENT", "The storage transport cannot declare a plugin identity")
	}
	driver.Identity = driver.Identity.Clone()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.drivers == nil {
		r.drivers = map[string]Driver{}
	}
	if _, exists := r.drivers[driver.Name]; exists {
		return domain.Fail("CONFLICT", "Storage backend is already registered")
	}
	if r == Default {
		if err := plugindb.Register(driver.Name, driver.OpenPluginState, driver.ReadPluginState, driver.Identity); err != nil {
			return err
		}
	}
	r.drivers[driver.Name] = driver
	return nil
}

func (r *Registry) Lookup(name string) (Driver, error) {
	if name == "" {
		name = "sqlite"
	}
	r.mu.RLock()
	driver, exists := r.drivers[name]
	r.mu.RUnlock()
	if !exists {
		return Driver{}, domain.Fail("UNSUPPORTED", "Storage backend is not registered")
	}
	driver.Identity = driver.Identity.Clone()
	return driver, nil
}

// Drivers 返回实现插件的配置声明副本，包括当前未选用的实现。
func (r *Registry) Drivers() []Driver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	drivers := make([]Driver, 0, len(r.drivers))
	for _, driver := range r.drivers {
		if driver.Identity != nil {
			driver.Identity = driver.Identity.Clone()
			drivers = append(drivers, driver)
		}
	}
	slices.SortFunc(drivers, func(a, b Driver) int { return cmp.Compare(a.Name, b.Name) })
	return drivers
}

func copyOptions(options Options) (Options, error) {
	if !filepath.IsAbs(options.DataRoot) {
		return Options{}, domain.Fail("INVALID_ARGUMENT", "Storage data root must be absolute")
	}
	options.Values = maps.Clone(options.Values)
	options.Args = slices.Clone(options.Args)
	return options, nil
}

func missing(value any) bool {
	return value == nil || reflect.ValueOf(value).Kind() == reflect.Pointer && reflect.ValueOf(value).IsNil()
}

func (r *Registry) Open(ctx context.Context, name string, options Options) (Backend, error) {
	driver, err := r.Lookup(name)
	if err != nil {
		return nil, err
	}
	options, err = copyOptions(options)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	store, err := driver.Open(ctx, options)
	if err != nil {
		if !missing(store) {
			_ = store.Close()
		}
		return nil, err
	}
	if missing(store) {
		return nil, domain.Fail("TEMPORARY_FAILURE", "Storage backend returned no store")
	}
	return store, nil
}

func (r *Registry) OpenMaintenance(ctx context.Context, name string, options Options) (Maintenance, error) {
	driver, err := r.Lookup(name)
	if err != nil {
		return nil, err
	}
	options, err = copyOptions(options)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	store, err := driver.OpenMaintenance(ctx, options)
	if err != nil {
		if !missing(store) {
			_ = store.Close()
		}
		return nil, err
	}
	if missing(store) {
		return nil, domain.Fail("TEMPORARY_FAILURE", "Storage backend returned no maintenance store")
	}
	return store, nil
}
