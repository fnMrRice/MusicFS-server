package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func (s *Store) EnsurePlaylistTrackSources(ctx context.Context, owner, instance, account string, items []online.TrackLookup) ([]playlists.RegisteredTrack, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	writeTrack, err := tx.PrepareContext(ctx, upsertOnlineTrack)
	if err != nil {
		return nil, err
	}
	defer writeTrack.Close()
	var additions []catalogAddition
	sources := make([]playlists.RegisteredTrack, 0, len(items))
	for _, item := range items {
		source, err := ensureRemoteSource(ctx, tx, owner, playlists.RemoteRef{InstanceID: instance, AccountID: account, ExternalID: item.ExternalID})
		if err != nil {
			return nil, err
		}
		ref := playlists.RegisteredTrack{ID: source.ID}
		ref.SourceTrackID, err = importPlaylistSource(ctx, tx, writeTrack, owner, instance, item, &additions)
		if err != nil {
			return nil, err
		}
		sources = append(sources, ref)
	}
	if err = attachNewCatalogSources(ctx, tx, owner, instance, additions); err != nil {
		return nil, err
	}
	for i, ref := range sources {
		sources[i].TrackID, err = personalTrackID(ctx, tx, owner, ref.SourceTrackID)
		if err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE library_revision SET revision=revision+1"); err != nil {
		return nil, err
	}
	return sources, tx.Commit()
}

func ensureRemoteSource(ctx context.Context, tx *sql.Tx, owner string, ref playlists.RemoteRef) (playlists.RemoteSource, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT id FROM remote_sources WHERE owner=? AND instance_id=? AND account_id=? AND external_id=?", owner, ref.InstanceID, ref.AccountID, ref.ExternalID).Scan(&id)
	if err == nil {
		return readRemoteSource(tx.QueryRowContext(ctx, "SELECT document FROM remote_sources WHERE owner=? AND id=?", owner, id))
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return playlists.RemoteSource{}, err
	}
	source := playlists.RemoteSource{ID: domain.NewID(), RemoteRef: ref, PlaybackAvailability: "unsupported"}
	raw, err := json.Marshal(source)
	if err != nil {
		return source, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO remote_sources VALUES(?,?,?,?,?,?)", source.ID, owner, ref.InstanceID, ref.AccountID, ref.ExternalID, raw)
	return source, err
}
func (s *Store) FinishRemoteSync(ctx context.Context, ticket playlists.SyncJob, observation playlists.Observation) (playlists.Snapshot, error) {
	var empty playlists.Snapshot
	if err := observation.Validate(ticket.Binding.ExternalID); err != nil {
		return empty, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	j, p, err := activeRemoteJob(ctx, tx, ticket)
	if err != nil {
		return empty, err
	}
	var previous playlists.Snapshot
	if p.Revision > 0 {
		previous, err = readRemoteSnapshot(ctx, tx, j.Owner, p.ID, p.Revision)
		if err != nil {
			return empty, err
		}
	}
	sources := map[string]playlists.RemoteSource{}
	for _, entry := range observation.Entries {
		if _, ok := sources[entry.ExternalTrackID]; ok {
			continue
		}
		ref := j.Binding.RemoteRef
		ref.ExternalID = entry.ExternalTrackID
		source, e := ensureRemoteSource(ctx, tx, j.Owner, ref)
		if e != nil {
			return empty, e
		}
		sources[entry.ExternalTrackID] = source
	}
	next, err := playlists.Reconcile(previous, observation, playlists.Snapshot{PlaylistID: p.ID, Revision: p.Revision + 1, BindingRevision: p.BindingRevision, ObservationID: domain.NewID()}, sources)
	if err != nil {
		return empty, err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return empty, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO remote_playlist_snapshots VALUES(?,?,?,?)", p.ID, next.Revision, p.Owner, raw); err != nil {
		return empty, err
	}
	p.Revision = next.Revision
	p.Title = observation.Playlist.Title
	p.Stale = false
	p.Error = nil
	now := time.Now().UTC()
	p.LastSuccessAt = &now
	j.State = "succeeded"
	j.Error = nil
	j.ResultRevision = &next.Revision
	if err = saveRemotePlaylist(ctx, tx, &p, false); err != nil {
		return empty, err
	}
	if err = importPlaylistTracks(ctx, tx, j.Owner, j.Binding, observation); err != nil {
		return empty, err
	}
	if err = saveRemoteJob(ctx, tx, &j, false); err != nil {
		return empty, err
	}
	return next, tx.Commit()
}

var _ playlists.Repository = (*Store)(nil)
