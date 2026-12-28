// Package provider serves online clients over the plugin control protocol.
package provider

import (
	"context"
	"encoding/json"
	"io"
	"runtime"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginlog"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

type worker struct {
	ctx          context.Context
	peer         *pluginproto.Peer
	audioMu      sync.Mutex
	audio        map[string]*audioStream
	mu           sync.Mutex
	plugin       Plugin
	hello        pluginproto.OnlineHello
	client       Client
	slots        chan struct{}
	accountSlots chan struct{}
}

// Run serves one plugin instance until its context or protocol channel closes.
func Run(ctx context.Context, plugin Plugin, input io.ReadCloser, output io.WriteCloser) error {
	plugin.Descriptor = plugin.Descriptor.Clone()
	if err := plugin.Validate(); err != nil {
		return err
	}
	w := &worker{ctx: ctx, audio: make(map[string]*audioStream), plugin: plugin, slots: make(chan struct{}, 2), accountSlots: make(chan struct{}, 1)}
	defer w.closeAudio()
	w.mu.Lock()
	peer := pluginproto.NewPeer(ctx, input, output, "w-", w.handle)
	w.peer = peer
	w.mu.Unlock()
	peer.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.client != nil {
		w.client.Close()
	}
	return peer.Err()
}
func (w *worker) handle(ctx context.Context, method string, raw json.RawMessage) (result any, err error) {
	defer func() {
		if err != nil {
			err = rpcError(err)
		}
	}()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if method == "host.hello" {
		return w.handshake(raw)
	}
	w.mu.Lock()
	hello, client := w.hello, w.client
	w.mu.Unlock()
	if client == nil {
		return nil, pluginproto.Failure("PROTOCOL_MISMATCH", "Online handshake is required")
	}
	ctx = pluginlog.Context(ctx, w.plugin.Descriptor.Plugin.ID, hello.InstanceID)
	priority := false
	accountControl := false
	required := methodCapability(method)
	var scope pluginproto.Context
	var run func(context.Context) (any, error)
	switch method {
	case "provider.online.audioDescribe":
		var r pluginproto.OnlineAudioReference
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		if err = r.Validate(); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			audio, ok := client.(AudioClient)
			if !ok {
				return nil, unsupported()
			}
			description, err := audio.DescribeAudio(WithPlaybackQuality(ctx, r.Quality), r.ExternalID)
			if err == nil {
				err = description.Validate()
			}
			if err == nil && description.ExternalID != r.ExternalID {
				err = pluginproto.Failure("PROTOCOL_MISMATCH", "Online audio identity mismatch")
			}
			return description, err
		}
	case "provider.online.audioOpen":
		var r pluginproto.OnlineAudioReference
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		if err = r.Validate(); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			return w.openAudio(ctx, client, r.ExternalID, r.Quality, scope)
		}
	case "provider.online.audioRead", "provider.online.audioClose":
		var r pluginproto.OnlineAudioRead
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		if !pluginproto.ValidOnlineAudioID(r.StreamID) || r.Offset < 0 {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid audio stream request")
		}
		scope = r.Context
		// 每个实例最多打开两条音频流，每条流串行读取。后台查询占满时仍须允许读取和关闭已有流。
		priority = true
		run = func(ctx context.Context) (any, error) {
			return w.readAudio(ctx, r, method == "provider.online.audioClose")
		}
	case "provider.online.account":
		var r pluginproto.OnlineAccount
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		priority = r.Request.Action == "signalCancel" || r.Request.Action == "logout"
		accountControl = !priority
		run = func(ctx context.Context) (any, error) { return client.Account(ctx, r.Request) }
	case "provider.online.describe", "provider.online.accountOptions":
		accountControl = method == "provider.online.accountOptions"
		var r pluginproto.OnlineScope
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			if method == "provider.online.accountOptions" {
				return w.loginOptions(ctx, client)
			}
			return w.plugin.Descriptor, nil
		}
	case "provider.online.search":
		var r pluginproto.OnlineSearch
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		kind := r.Kind
		if kind == "" {
			kind = "tracks"
		}
		required = "search." + kind
		run = func(ctx context.Context) (any, error) {
			return client.Search(ctx, online.SearchRequest{Kind: r.Kind, Query: r.Query, Limit: r.Limit, Cursor: r.Cursor})
		}
	case "provider.online.trackComments":
		var r pluginproto.OnlineCommentQuery
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			reader, ok := client.(TrackCommentReader)
			if !ok {
				return nil, unsupported()
			}
			policy := w.plugin.Descriptor.Resources
			if r.Validate() != nil || online.ReferenceURL(policy.Tracks, r.ExternalID) == "" {
				return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid comment query")
			}
			page, err := reader.TrackComments(ctx, r.CommentQuery)
			if err == nil {
				err = online.ValidateComments(policy, page, r.CommentQuery)
			}
			return page, err
		}
	case "provider.online.postTrackComment":
		var r pluginproto.OnlineCommentPost
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope, required = r.Context, r.Capability()
		run = func(ctx context.Context) (any, error) {
			writer, ok := client.(TrackCommentWriter)
			if !ok {
				return nil, unsupported()
			}
			if r.Validate() != nil || online.ReferenceURL(w.plugin.Descriptor.Resources.Tracks, r.ExternalID) == "" {
				return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid comment submission")
			}
			receipt, err := writer.PostTrackComment(ctx, r.CommentPost)
			if err == nil {
				err = receipt.Validate()
			}
			return receipt, err
		}
	case "provider.online.metadata", "provider.online.trackDetails", "provider.online.playlist", "provider.online.resolve":
		var r pluginproto.OnlineReference
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			switch method {
			case "provider.online.metadata":
				return client.Metadata(ctx, r.ExternalID)
			case "provider.online.trackDetails":
				details, err := client.TrackDetails(ctx, r.ExternalID)
				if err == nil {
					err = details.Validate(r.ExternalID)
				}
				return details, err
			case "provider.online.playlist":
				return client.ObservePlaylist(ctx, r.ExternalID)
			default:
				return nil, client.Resolve(ctx, r.ExternalID)
			}
		}
	case "provider.online.album", "provider.online.artist":
		var r pluginproto.OnlineReference
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			if method == "provider.online.album" {
				return client.Album(ctx, r.ExternalID)
			}
			return client.Artist(ctx, r.ExternalID)
		}
	case "provider.online.albumTracks", "provider.online.artistAlbums", "provider.online.artistTracks":
		var r pluginproto.OnlineEntityPage
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			switch method {
			case "provider.online.albumTracks":
				return client.AlbumTracks(ctx, r.EntityPageRequest)
			case "provider.online.artistAlbums":
				return client.ArtistAlbums(ctx, r.EntityPageRequest)
			default:
				return client.ArtistTracks(ctx, r.EntityPageRequest)
			}
		}
	case "provider.online.metadataBatch":
		var r pluginproto.OnlineTrackBatch
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) { return client.MetadataBatch(ctx, r.ExternalIDs) }
	case "provider.online.playlistTracks":
		var r pluginproto.OnlinePlaylistTracks
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) { return client.PlaylistTracks(ctx, r.PlaylistTracksRequest) }
	case "provider.online.playlists":
		var r pluginproto.OnlinePlaylists
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) { return client.Playlists(ctx, r.PlaylistsRequest) }
	case "provider.online.addPlaylistTrack", "provider.online.playlistTrackComposers":
		var r pluginproto.OnlinePlaylistTrackAddition
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			if method == "provider.online.playlistTrackComposers" {
				reader, ok := client.(PlaylistComposerReader)
				if !ok {
					return nil, unsupported()
				}
				return reader.PlaylistTrackComposers(ctx, r.PlaylistTrackAddition)
			}
			writer, ok := client.(PlaylistTrackWriter)
			if !ok {
				return nil, unsupported()
			}
			return writer.AddPlaylistTrack(ctx, r.PlaylistTrackAddition)
		}
	case "provider.online.recommendations", "provider.online.dailySongs":
		var r pluginproto.OnlineRecommendations
		if err = pluginproto.DecodeOnline(raw, &r); err != nil {
			return nil, err
		}
		scope = r.Context
		run = func(ctx context.Context) (any, error) {
			if method == "provider.online.dailySongs" {
				return client.DailySongs(ctx, r.Limit)
			}
			return client.PublicRecommendations(ctx, r.Limit)
		}
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "Unknown online provider method")
	}
	if err = hello.ValidateScope(scope); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(scope.TimeoutMs)*time.Millisecond)
	defer cancel()
	// 账号操作（含恢复凭据校验）不争用后台元数据槽。普通账号操作串行，退出仍可立即撤销授权。
	if accountControl {
		select {
		case w.accountSlots <- struct{}{}:
			defer func() { <-w.accountSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else if !priority {
		select {
		case w.slots <- struct{}{}:
			defer func() { <-w.slots }()
		default:
			return nil, pluginproto.Failure("RATE_LIMITED", "Online worker is busy")
		}
	}
	if required != "" && !w.plugin.supports(required) {
		if w.plugin.Descriptor.Authentication == "anonymous" {
			return nil, pluginproto.Failure("UNSUPPORTED", "Online capability is not enabled by this plugin")
		}
		// Preserve login-first behavior without making supported requests read
		// account state twice. Implementations authorize their enabled methods.
		account, accountErr := client.Account(ctx, online.AccountRequest{Action: "state"})
		if accountErr != nil {
			return nil, accountErr
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if account.View.State != "signedIn" || account.View.AccountID == "" || account.View.Revision == "" {
			return nil, pluginproto.Failure("PLATFORM_AUTH_REQUIRED", "Sign in to the music platform")
		}
		return nil, pluginproto.Failure("UNSUPPORTED", "Online capability is not enabled by this plugin")
	}
	value, err := run(ctx)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	result = pluginproto.OnlineResult[any]{Context: scope, Value: value}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, pluginproto.Failure("PROTOCOL_MISMATCH", "Invalid online response")
	}
	if len(encoded) > pluginproto.MaxMessageBytes-4096 {
		return nil, pluginproto.Failure("UNSUPPORTED", "Online metadata exceeds the control message limit")
	}
	return result, nil
}

func (w *worker) handshake(raw json.RawMessage) (pluginproto.Ready, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var hello pluginproto.OnlineHello
	if pluginproto.DecodeOnline(raw, &hello) != nil || hello.Validate() != nil || w.client != nil {
		return pluginproto.Ready{}, pluginproto.Failure("PROTOCOL_MISMATCH", "Invalid online handshake")
	}
	client, err := w.plugin.NewClient(online.Scope{UserID: hello.UserID, InstanceID: hello.InstanceID}, time.Duration(hello.TimeoutMs)*time.Millisecond)
	if err != nil {
		return pluginproto.Ready{}, err
	}
	if client == nil {
		return pluginproto.Ready{}, pluginproto.Failure("TEMPORARY_FAILURE", "Online plugin factory returned no client")
	}
	w.hello, w.client = hello, client
	manifest := pluginproto.Manifest{Plugin: w.plugin.Descriptor.Plugin, PluginVersion: w.plugin.Version, ProtocolVersion: pluginproto.ProtocolVersion, SupportsMultipleInstances: true, SourceType: "network", Roles: []string{"provider"}, Capabilities: w.plugin.capabilities(), Systems: []string{runtime.GOOS}, Architectures: []string{runtime.GOARCH}, MaxMessageBytes: pluginproto.MaxMessageBytes, MaxPageItems: online.MaxPageItems}
	return pluginproto.Ready{Manifest: manifest, InstanceID: hello.InstanceID, Nonce: hello.Nonce}, nil
}
