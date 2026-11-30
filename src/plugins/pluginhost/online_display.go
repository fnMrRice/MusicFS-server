package pluginhost

import (
	"context"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

func (w *OnlineWorker) MetadataBatch(ctx context.Context, ids []string) (online.TrackBatch, error) {
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.TrackBatch{}, err
	}
	result, err := onlineCall[online.TrackBatch](ctx, w, "provider.online.metadataBatch", scope, pluginproto.OnlineTrackBatch{Context: scope, ExternalIDs: ids})
	if err == nil {
		err = online.ValidateTrackBatch(w.descriptor.Resources, result, ids)
	}
	if err != nil {
		return online.TrackBatch{}, err
	}
	return result, nil
}

func (w *OnlineWorker) AddPlaylistTrack(ctx context.Context, r online.PlaylistTrackAddition) (bool, error) {
	scope, err := w.newScope(ctx)
	if err != nil {
		return false, err
	}
	ack, err := onlineCall[*bool](ctx, w, "provider.online.addPlaylistTrack", scope, pluginproto.OnlinePlaylistTrackAddition{Context: scope, PlaylistTrackAddition: r})
	if err != nil {
		return false, err
	}
	if ack == nil {
		return false, domain.Fail("PROTOCOL_MISMATCH", "Missing playlist update confirmation")
	}
	return *ack, nil
}

func (w *OnlineWorker) PlaylistTrackComposers(ctx context.Context, r online.PlaylistTrackAddition) (online.TrackComposerCredits, error) {
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.TrackComposerCredits{}, err
	}
	credits, err := onlineCall[online.TrackComposerCredits](ctx, w, "provider.online.playlistTrackComposers", scope, pluginproto.OnlinePlaylistTrackAddition{Context: scope, PlaylistTrackAddition: r})
	if err == nil {
		err = credits.Validate(r.TrackID)
	}
	return credits, err
}
func (w *OnlineWorker) PlaylistTracks(ctx context.Context, r online.PlaylistTracksRequest) (online.PlaylistTracksPage, error) {
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.PlaylistTracksPage{}, err
	}
	result, err := onlineCall[online.PlaylistTracksPage](ctx, w, "provider.online.playlistTracks", scope, pluginproto.OnlinePlaylistTracks{Context: scope, PlaylistTracksRequest: r})
	if err == nil {
		err = online.ValidatePlaylistTracks(w.descriptor.Resources, result, r)
	}
	if err != nil {
		return online.PlaylistTracksPage{}, err
	}
	return result, nil
}

func (w *OnlineWorker) Playlists(ctx context.Context, r online.PlaylistsRequest) (online.PlaylistsPage, error) {
	scope, err := w.newScope(ctx)
	if err != nil {
		return online.PlaylistsPage{}, err
	}
	result, err := onlineCall[online.PlaylistsPage](ctx, w, "provider.online.playlists", scope, pluginproto.OnlinePlaylists{Context: scope, PlaylistsRequest: r})
	if err == nil {
		err = online.ValidatePlaylists(w.descriptor.Resources, result, r.Limit)
	}
	if err != nil {
		return online.PlaylistsPage{}, err
	}
	return result, nil
}
