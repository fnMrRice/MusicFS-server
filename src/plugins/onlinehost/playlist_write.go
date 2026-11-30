package onlinehost

import (
	"context"
	"errors"
	"log/slog"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/provider"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func playlistWriteAccess(ctx context.Context, r Runtime, ref playlists.RemoteRef) (provider.PlaylistTrackWriter, error) {
	if ref.Validate() != nil || ref.AccountID == "" || online.ReferenceURL(r.descriptor.Resources.Playlists, ref.ExternalID) == "" {
		return nil, playlists.Invalid()
	}
	view, err := platformSession(ctx, r)
	if err != nil {
		return nil, err
	}
	if view.AccountID != ref.AccountID {
		return nil, domain.Fail("ACCESS_DENIED", "Platform account does not match the linked playlist")
	}
	if writer, ok := r.Provider.(provider.PlaylistTrackWriter); ok {
		for _, capability := range r.descriptor.Capabilities {
			if capability.Name == "playlist.addTracks" && capability.Supported {
				return writer, nil
			}
		}
	}
	return nil, domain.Fail("UNSUPPORTED", "This source does not support playlist updates")
}

func (s *Service) AuthorizePlaylistWrite(ctx context.Context, owner string, ref playlists.RemoteRef) (playlists.Binding, error) {
	return call(ctx, s, owner, ref.InstanceID, func(ctx context.Context, r Runtime) (playlists.Binding, error) {
		if _, err := playlistWriteAccess(ctx, r, ref); err != nil {
			return playlists.Binding{}, err
		}
		observation, err := r.Provider.ObservePlaylist(ctx, ref.ExternalID)
		if err != nil {
			return playlists.Binding{}, err
		}
		if observation.Playlist.ExternalID != ref.ExternalID || !observation.Playlist.Writable {
			return playlists.Binding{}, domain.Fail("ACCESS_DENIED", "Only a playlist owned by this account can be linked")
		}
		return playlists.Binding{RemoteRef: ref, Platform: r.Platform, ConfigRevision: r.ConfigRevision}, nil
	})
}

func (s *Service) AddPlaylistTrack(ctx context.Context, owner string, ref playlists.RemoteRef, trackID string, confirmOrigin bool) (int64, error) {
	var changed bool
	stamp, err := call(ctx, s, owner, ref.InstanceID, func(ctx context.Context, r Runtime) (int64, error) {
		writer, err := playlistWriteAccess(ctx, r, ref)
		if err != nil {
			return 0, err
		}
		if online.ReferenceURL(r.descriptor.Resources.Tracks, trackID) == "" {
			return 0, playlists.Invalid()
		}
		added, err := writer.AddPlaylistTrack(ctx, online.PlaylistTrackAddition{AccountID: ref.AccountID, ExternalID: ref.ExternalID, TrackID: trackID})
		if err != nil || !added {
			return 0, err
		}
		changed = true
		if !confirmOrigin {
			return 0, nil
		}
		// 上游已成功添加。只把出处绑定到可识别的这次成员关系，后续重新添加不能继承它。
		observation, err := r.Provider.ObservePlaylist(ctx, ref.ExternalID)
		if err != nil || !observation.Playlist.Writable || observation.Playlist.ExternalID != ref.ExternalID {
			return 0, nil
		}
		var stamp int64
		for _, e := range observation.Entries {
			if e.ExternalTrackID == trackID {
				if stamp > 0 || e.AddedAtMS <= 0 {
					return 0, nil
				}
				stamp = e.AddedAtMS
			}
		}
		return stamp, nil
	})
	if changed && s.playlistCache != nil {
		if err := s.playlistCache.invalidate(ctx, owner, ref.InstanceID, "playlist:"+ref.ExternalID); err != nil {
			slog.WarnContext(ctx, "Could not refresh linked playlist cache", "instance", ref.InstanceID)
		}
	}
	return stamp, err
}

// PlaylistTrackComposers 仅为关联歌单的候选曲目补取作曲署名。
func (s *Service) PlaylistTrackComposers(ctx context.Context, owner string, ref playlists.RemoteRef, trackID string) ([]string, error) {
	return call(ctx, s, owner, ref.InstanceID, func(ctx context.Context, r Runtime) ([]string, error) {
		if _, err := playlistWriteAccess(ctx, r, ref); err != nil {
			return nil, err
		}
		if online.ReferenceURL(r.descriptor.Resources.Tracks, trackID) == "" {
			return nil, playlists.Invalid()
		}
		reader, ok := r.Provider.(provider.PlaylistComposerReader)
		if !ok {
			return nil, domain.Fail("UNSUPPORTED", "This source does not provide playlist track composer credits")
		}
		credits, err := reader.PlaylistTrackComposers(ctx, online.PlaylistTrackAddition{AccountID: ref.AccountID, ExternalID: ref.ExternalID, TrackID: trackID})
		var failure *domain.Error
		if errors.As(err, &failure) && failure.Code == "NOT_FOUND" {
			return []string{}, nil
		}
		if err == nil {
			err = credits.Validate(trackID)
		}
		if err != nil {
			return nil, err
		}
		return credits.Composers, nil
	})
}
