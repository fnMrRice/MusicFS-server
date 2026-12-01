package sqlite

import (
	"context"
	"encoding/json"
)

// 查询当前副本中已忽略的音轨，不改写用于重导入的完整目录树。
func (s *Store) IgnoredPackageSources(ctx context.Context, owner string, sourceIDs []string) ([]string, error) {
	ids, err := json.Marshal(sourceIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM tracks WHERE owner=? AND ignored=1
		AND id IN (SELECT value FROM json_each(?))`, owner, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ignored []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ignored = append(ignored, id)
	}
	return ignored, rows.Err()
}
