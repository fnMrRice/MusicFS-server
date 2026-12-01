package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// 已忽略的来源只能恢复。规范曲目还有其他可用来源时仍可操作，纯资料曲目也保留原行为。
func checkMusicTrackActions(ctx context.Context, tx *sql.Tx, owner string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	var ignored bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?) requested
 WHERE EXISTS(SELECT 1 FROM tracks t WHERE t.owner=? AND t.id=requested.value AND t.ignored=1)
 OR EXISTS(SELECT 1 FROM music_sources s JOIN tracks t ON t.id=s.id AND t.owner=s.owner
   WHERE s.owner=? AND s.track_id=requested.value GROUP BY s.track_id HAVING min(t.ignored)=1))`,
		string(raw), owner, owner).Scan(&ignored)
	if err != nil {
		return err
	}
	if ignored {
		return domain.Fail("NOT_FOUND", "Music source is ignored")
	}
	return nil
}
