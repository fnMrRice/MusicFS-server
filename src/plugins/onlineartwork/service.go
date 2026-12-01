// Package onlineartwork 将曲目来源的官方封面按需保存为本地媒体对象。
package onlineartwork

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
	"github.com/fnMrRice/MusicFS-server/src/storage/mediastore"
)

type Tracks interface {
	Track(context.Context, string, string) (library.Track, error)
}

type Metadata interface {
	Runtime(context.Context, string, string, string) (onlinehost.Runtime, error)
	MetadataBatch(context.Context, string, string, []string) (online.TrackBatch, error)
}

type Service struct {
	remoteFilesDisabled bool
	tracks              Tracks
	online              Metadata
	media               *mediastore.ContentService
	reader              httpfile.Reader
	batch               coverBatches
	mu                  sync.Mutex
	requests            map[[2]string]*pendingArtwork
	changed             chan struct{}
	gate                chan struct{}
}

func New(tracks Tracks, provider Metadata, media *mediastore.ContentService, transport http.RoundTripper) *Service {
	s := &Service{tracks: tracks, online: provider, media: media, gate: make(chan struct{}, 6), requests: map[[2]string]*pendingArtwork{}, changed: make(chan struct{})}
	s.reader = httpfile.Reader{Transport: transport, Accept: "image/jpeg, image/png", Authorize: func(ctx context.Context, raw string) (string, error) {
		if library.NetEaseArtworkURL(raw) == "" {
			return "", domain.Fail("ACCESS_DENIED", "Invalid artwork destination")
		}
		return raw, nil
	}}
	s.batch = coverBatches{provider: provider, pending: make(map[scope][]*coverQuery), slots: make(chan struct{}, 2)}
	return s
}

// Open 优先交付当前用户曲目已选定的本地媒体，远端实例只参与缺失封面的获取。
func (s *Service) Open(ctx context.Context, owner, id string) (mediastore.ContentObject, io.ReadCloser, error) {
	var empty mediastore.ContentObject
	t, err := s.tracks.Track(ctx, owner, id)
	if err != nil {
		return empty, nil, err
	}
	if t.RootID != "online-audio" || t.Path != "" {
		return empty, nil, missing()
	}
	if t.CoverObjectID != nil {
		return s.media.Open(ctx, owner, *t.CoverObjectID)
	}
	if t.Availability != "available" {
		return empty, nil, missing()
	}
	object, err := s.waitArtwork(ctx, owner, t)
	if err != nil {
		return empty, nil, err
	}
	return s.media.Open(ctx, owner, object)
}

func missing() error { return domain.Fail("NOT_FOUND", "No online artwork is available") }

// RemoteURL 给专辑封面缓存提供已授权来源的官方地址。
func (s *Service) RemoteURL(ctx context.Context, owner, id string, refresh bool) (string, error) {
	t, err := s.tracks.Track(ctx, owner, id)
	if err != nil {
		return "", err
	}
	if t.RootID != "online-audio" || t.Path != "" || t.Availability != "available" {
		return "", missing()
	}
	return s.remoteURL(ctx, owner, t, refresh)
}

func (s *Service) remoteURL(ctx context.Context, owner string, t library.Track, refresh bool) (string, error) {
	r, err := s.online.Runtime(ctx, owner, t.ProviderID, "")
	if err != nil {
		return "", err
	}
	if r.Platform != online.Netease {
		return "", missing()
	}
	raw := t.ProviderCoverURL
	if refresh || raw == "" {
		raw, err = s.batch.lookup(ctx, scope{owner, t.ProviderID}, t.ExternalID)
		if err != nil {
			return "", err
		}
	}
	raw = library.NetEaseArtworkURL(raw)
	if raw == "" {
		return "", missing()
	}
	return raw, nil
}

func (s *Service) objectID(ctx context.Context, owner string, t library.Track) (string, error) {
	id := t.ID
	raw, err := s.remoteURL(ctx, owner, t, false)
	if err != nil {
		return "", err
	}
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	selection, err := s.media.ContentSelection(ctx, owner, id)
	if err != nil {
		return "", err
	}
	if selection.Target.SourceTrackID != t.ID || selection.Target.AssetID != t.AssetID || selection.Target.AssetVersion != t.Version {
		return "", domain.Fail("RESOURCE_CHANGED", "Artwork target changed")
	}
	for _, binding := range selection.Bindings {
		if binding.Field == "artwork" && binding.Current && binding.State == "available" {
			return binding.ObjectID, nil
		}
	}
	body, _, err := s.openArtwork(ctx, raw)
	if err != nil {
		return "", err
	}
	defer body.Close()
	meta := mediastore.ContentMetadata{Target: selection.Target, Field: "artwork", Origin: mediastore.Origin{Kind: "import", InstanceID: t.ProviderID, CandidateID: t.ExternalID}}
	// 网易云部分 .jpg 地址实际提供 PNG。媒体库按完整解码结果确定格式，并限制字节数和像素数。
	object, err := s.media.UploadBackground(ctx, owner, meta, "", domain.NewID(), body)
	if err != nil {
		return "", err
	}
	_, chooseErr := s.media.SelectContent(ctx, owner, mediastore.SelectRequest{Target: selection.Target, ExpectedRevision: selection.Revision, ObjectID: object.ID, Automatic: true}, domain.NewID())
	// 录音封面属于用户选择，下载期间另一个客户端可能已经完成了选择。
	current, err := s.tracks.Track(ctx, owner, id)
	if err != nil {
		return "", err
	}
	if current.CoverObjectID != nil {
		return *current.CoverObjectID, nil
	}
	if chooseErr != nil {
		return "", chooseErr
	}
	return "", missing()
}

// OpenRemoteArtwork 为专辑封面缓存打开授权曲目的封面。
func (s *Service) OpenRemoteArtwork(ctx context.Context, owner, id string, refresh bool) (io.ReadCloser, string, error) {
	raw, err := s.RemoteURL(ctx, owner, id, refresh)
	if err != nil {
		return nil, "", err
	}
	return s.openArtwork(ctx, raw)
}

// DisableRemoteFiles 保留已缓存的封面，关闭这次启动的 HTTP 文件获取。
func (s *Service) DisableRemoteFiles() { s.remoteFilesDisabled = true }

func (s *Service) openArtwork(ctx context.Context, raw string) (io.ReadCloser, string, error) {
	if s.remoteFilesDisabled {
		return nil, "", domain.Fail("SOURCE_UNAVAILABLE", "HTTP file provider is disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	resp, err := s.reader.Open(ctx, raw)
	if err != nil {
		cancel()
		return nil, "", domain.Fail("SOURCE_UNAVAILABLE", "Artwork request failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		if resp.StatusCode == http.StatusNotFound {
			return nil, "", missing()
		}
		return nil, "", domain.Fail("SOURCE_UNAVAILABLE", "Artwork is unavailable")
	}
	return &artworkBody{resp.Body, cancel}, resp.Header.Get("Content-Type"), nil
}

type artworkBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *artworkBody) Close() error { b.cancel(); return b.ReadCloser.Close() }
