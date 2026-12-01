package sqlite

import (
	"context"
	"database/sql"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

func (s *Store) DeleteWork(ctx context.Context, owner, id string) error {
	if !works.ValidID(owner) || !works.ValidID(id) {
		return domain.Fail("INVALID_ARGUMENT", "Invalid work identifier")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE works SET deleted=1 WHERE owner=? AND id=? AND deleted=0", owner, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM works WHERE owner=? AND id=?)", owner, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return domain.Fail("NOT_FOUND", "Work not found")
		}
		return nil
	}
	return commitWorkVisibility(ctx, tx)
}

func (s *Store) PurgeDeletedWorks(ctx context.Context, owner string) (int64, error) {
	if !works.ValidID(owner) {
		return 0, domain.Fail("INVALID_ARGUMENT", "Invalid work owner")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 作品包、署名和标签通过外键清理；幂等回执也保存作品或包的资料副本。
	_, err = tx.ExecContext(ctx, `DELETE FROM idempotency WHERE owner=? AND route LIKE 'works/%'
		AND json_extract(result,'$.workId') IN (SELECT id FROM works WHERE owner=? AND deleted=1)`, owner, owner)
	if err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM works WHERE owner=? AND deleted=1", owner)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return 0, err
	}
	if err = commitWorkVisibility(ctx, tx); err != nil {
		return 0, err
	}
	return count, nil
}

func commitWorkVisibility(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "UPDATE library_revision SET revision=revision+1"); err != nil {
		return err
	}
	return tx.Commit()
}
