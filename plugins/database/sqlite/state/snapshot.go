package state

import (
	"context"
	"os"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// Snapshot 将停机状态库连同已提交的 WAL 内容导出为独立文件。首次启动前允许尚未建库。
func Snapshot(ctx context.Context, source, destination string, maxBytes int64) (bool, error) {
	info, err := os.Lstat(source)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, domain.Fail("INVALID_ARGUMENT", "An existing regular plugin state database is required")
	}
	db, err := openDatabase(source, "mode=ro")
	if err != nil {
		return false, err
	}
	defer db.Close()
	if err := checkSchema(ctx, db, false); err != nil {
		return false, err
	}
	var count, size int64
	if err = db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&count); err != nil {
		return false, err
	}
	if err = db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
		return false, err
	}
	if count < 0 || size <= 0 || count > maxBytes/size {
		return false, domain.Fail("RATE_LIMITED", "Backup plugin state exceeds its size limit")
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return false, err
	}
	defer out.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", destination); err != nil {
		return false, err
	}
	if err := out.Sync(); err != nil {
		return false, err
	}
	return true, out.Close()
}
