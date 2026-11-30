package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

// 仅在平台确认本次加入且返回精确的成员时间后调用。凭据与队列结项一并提交。
func (s *Store) ConfirmPlaylistAddition(ctx context.Context, id int64, externalTrackID string, addedAtMS int64) error {
	if id <= 0 || !playlists.ValidID(externalTrackID) || addedAtMS <= 0 {
		return playlists.Invalid()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var trackID string
	var pendingMatch, origin sql.NullString
	var ref playlists.RemoteRef
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT l.owner,l.instance_id,l.account_id,l.external_id,a.track_id,a.composer_match,a.added_from
		FROM playlist_link_additions a JOIN playlist_links l ON l.id=a.link_id WHERE a.id=?`, id).
		Scan(&owner, &ref.InstanceID, &ref.AccountID, &ref.ExternalID, &trackID, &pendingMatch, &origin)
	if errors.Is(err, sql.ErrNoRows) {
		// 已提交的回执重试、或写入过程中解绑，均不应新建一条归因。
		return nil
	}
	if err != nil {
		return err
	}
	if pendingMatch.Valid || trackID != externalTrackID {
		return playlists.Invalid()
	}
	if origin.Valid {
		_, err = tx.ExecContext(ctx, `INSERT INTO playlist_remote_added_from(owner,instance_id,account_id,external_id,track_id,added_at_ms,added_from)
			VALUES(?,?,?,?,?,?,?) ON CONFLICT(owner,instance_id,account_id,external_id,track_id,added_at_ms) DO NOTHING`,
			owner, ref.InstanceID, ref.AccountID, ref.ExternalID, trackID, addedAtMS, origin.String)
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM playlist_link_additions WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// 按当前观测到的成员时间读取，同一首歌后来被移除再添加时不会沿用旧出处。
func (s *Store) PlaylistAddedFrom(ctx context.Context, owner string, ref playlists.RemoteRef, members map[string]int64) (map[string]playlists.AddedFrom, error) {
	wanted := make([]playlistMember, 0, len(members))
	for id, stamp := range members {
		if stamp > 0 {
			wanted = append(wanted, playlistMember{id, stamp})
		}
	}
	matched, err := playlistMemberOrigins(ctx, s.DB, owner, ref, wanted)
	if err != nil {
		return nil, err
	}
	result := make(map[string]playlists.AddedFrom, len(matched))
	for member, origin := range matched {
		result[member.ID] = *origin
	}
	return result, nil
}

type playlistMember struct {
	ID   string `json:"id"`
	Time int64  `json:"time"`
}

func remoteMember(entry playlists.Entry, ref playlists.RemoteRef) playlistMember {
	if entry.Source.InstanceID != ref.InstanceID || entry.Source.AccountID != ref.AccountID {
		return playlistMember{}
	}
	member := playlistMember{ID: entry.Source.ExternalID}
	if entry.AddedAtMS != nil {
		member.Time = *entry.AddedAtMS
	}
	return member
}

func (b *playlistBuilder) remoteOrigins(snapshot playlists.Snapshot, ref playlists.RemoteRef) (map[string]*playlists.AddedFrom, error) {
	wanted := make([]playlistMember, 0, len(snapshot.ObservedAddedAtPositions))
	members := map[string]playlistMember{}
	for _, index := range snapshot.ObservedAddedAtPositions {
		if index < 0 || index >= len(snapshot.Entries) {
			return nil, playlists.Invalid()
		}
		entry := snapshot.Entries[index]
		if member := remoteMember(entry, ref); entry.State == "present" && member.Time > 0 {
			wanted = append(wanted, member)
			members[entry.ID] = member
		}
	}
	origins, err := playlistMemberOrigins(b.ctx, b.tx, b.owner, ref, wanted)
	if err != nil {
		return nil, err
	}
	result := make(map[string]*playlists.AddedFrom, len(origins))
	for id, member := range members {
		if origin := origins[member]; origin != nil {
			result[id] = origin
		}
	}
	return result, nil
}

func playlistMemberOrigins(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, owner string, ref playlists.RemoteRef, wanted []playlistMember) (map[playlistMember]*playlists.AddedFrom, error) {
	result := map[playlistMember]*playlists.AddedFrom{}
	if ref.AccountID == "" || len(wanted) == 0 {
		return result, nil
	}
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(wanted)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT p.track_id,p.added_at_ms,p.added_from FROM json_each(?) m
		JOIN playlist_remote_added_from p ON p.track_id=json_extract(m.value,'$.id') AND p.added_at_ms=CAST(json_extract(m.value,'$.time') AS BIGINT)
		WHERE p.owner=? AND p.instance_id=? AND p.account_id=? AND p.external_id=?`, string(raw), owner, ref.InstanceID, ref.AccountID, ref.ExternalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var member playlistMember
		var encoded []byte
		if err := rows.Scan(&member.ID, &member.Time, &encoded); err != nil {
			return nil, err
		}
		var origin playlists.AddedFrom
		if err := json.Unmarshal(encoded, &origin); err != nil {
			return nil, err
		}
		result[member] = &origin
	}
	return result, rows.Err()
}
