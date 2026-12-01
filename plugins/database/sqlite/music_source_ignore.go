package sqlite

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

// 忽略状态绑定来源 ID，重扫、重新选择默认版本或合并录音时均保留。
func (s *Store) SetMusicSourceIgnored(ctx context.Context, owner, id string, ignored bool, key string) error {
	if !works.ValidID(id) || !works.ValidID(owner) || !works.ValidID(key) || len(key) < 8 {
		return domain.Fail("INVALID_ARGUMENT", "Invalid source visibility request")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	route := "music/sources/" + id + "/ignored"
	digest, err := writebackDigest(ignored)
	if err != nil {
		return err
	}
	if _, replay, err := contentIdempotency(ctx, tx, owner, route, key, digest); err != nil || replay {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE tracks SET ignored=? WHERE owner=? AND id=? AND ignored<>?", ignored, owner, id, ignored)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tracks WHERE owner=? AND id=?)", owner, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return domain.Fail("NOT_FOUND", "Music source not found")
		}
	} else {
		if _, err := tx.ExecContext(ctx, "UPDATE library_revision SET revision=revision+1"); err != nil {
			return err
		}
		if err := invalidatePersonalSource(ctx, tx, owner, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM library_snapshots WHERE owner=?", owner); err != nil {
			return err
		}
	}
	if err := saveContentIdempotency(ctx, tx, owner, route, key, digest, []byte("null")); err != nil {
		return err
	}
	return tx.Commit()
}
