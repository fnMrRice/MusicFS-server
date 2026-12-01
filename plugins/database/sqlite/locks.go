package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite/options"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// 锁紧跟数据库文件，确保不同数据目录的进程不能同时管理同一个主库或状态库。
func lockDatabases(paths ...string) (func() error, error) {
	var locks []*os.File
	release := sync.OnceValue(func() error {
		var err error
		for _, f := range locks {
			err = errors.Join(err, f.Close())
		}
		return err
	})
	for _, path := range paths {
		lock, err := lockDatabase(path)
		if err != nil {
			release()
			return nil, err
		}
		locks = append(locks, lock)
	}
	return release, nil
}

func lockDatabase(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	name := path + options.LockSuffix
	if info, err := os.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid SQLite lock file")
	}
	lock, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(lock); err != nil {
		lock.Close()
		return nil, domain.Fail("CONFLICT", "SQLite database is already in use or cannot be locked")
	}
	// SQLite 的日志和进程锁均由文件名决定，具有多个硬链接的库没有唯一的日志位置。
	file, err := os.Open(path)
	if err == nil {
		var links uint64
		links, err = linkCount(file)
		file.Close()
		if err == nil && links > 1 {
			err = errors.New("SQLite database files must have a single hard link")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}
