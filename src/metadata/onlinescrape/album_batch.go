package onlinescrape

import (
	"context"
	"errors"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/tasks"
)

type AlbumBatchProgress struct {
	Total, Processed, Saved, Skipped, NotFound, Failed int
}

// CollectBatchAlbums 固定筛选结果和修订，后续恢复执行时直接复用该清单。
func CollectBatchAlbums(ctx context.Context, repo music.Repository, owner, providerID, query string) ([]tasks.AlbumRevision, error) {
	albums := []tasks.AlbumRevision{}
	filter := music.Query{ProviderID: providerID, Q: query, UnscrapedOnly: true, Limit: 200}
	for {
		page, err := repo.MusicAlbums(ctx, owner, filter)
		if err != nil {
			return nil, err
		}
		for _, album := range page.Items {
			albums = append(albums, tasks.AlbumRevision{ID: album.ID, Revision: album.Revision})
		}
		if page.NextAfter == nil {
			break
		}
		filter.After = *page.NextAfter
	}
	return albums, nil
}

// AutoScrapeAlbums 固定本次筛选中尚未刮削的专辑及修订，逐张选用第一份完整发行版。
func (s *Service) AutoScrapeAlbums(ctx context.Context, repo music.Repository, owner, providerID, query string, progress func(AlbumBatchProgress) error) (AlbumBatchProgress, error) {
	albums, err := CollectBatchAlbums(ctx, repo, owner, providerID, query)
	if err != nil {
		return AlbumBatchProgress{}, err
	}
	return s.RunAlbumBatch(ctx, repo, owner, providerID, albums, AlbumBatchProgress{}, nil, func(p AlbumBatchProgress, _ error) error {
		if progress == nil {
			return nil
		}
		return progress(p)
	})
}

// RunAlbumBatch 在每张专辑落盘后保存进度；暂停与继续之间保留首个失败原因。
func (s *Service) RunAlbumBatch(ctx context.Context, repo music.Repository, owner, providerID string, albums []tasks.AlbumRevision, result AlbumBatchProgress, firstFailure error, progress func(AlbumBatchProgress, error) error) (AlbumBatchProgress, error) {
	result.Total = len(albums)
	if result.Processed < 0 || result.Processed > len(albums) {
		return result, domain.Fail("CONFLICT", "Invalid album task checkpoint")
	}
	if err := progress(result, firstFailure); err != nil {
		return result, err
	}
	for _, album := range albums[result.Processed:] {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		outcome, err := s.scrapeBatchAlbum(ctx, repo, owner, providerID, album)
		if err != nil && ctx.Err() != nil {
			return result, ctx.Err()
		}
		switch {
		case err != nil:
			result.Failed++
			if firstFailure == nil {
				firstFailure = err
			}
		case outcome == albumSaved:
			result.Saved++
		case outcome == albumChanged:
			result.Skipped++
		default:
			result.NotFound++
		}
		result.Processed++
		if err := progress(result, firstFailure); err != nil {
			return result, err
		}
	}
	return result, firstFailure
}

type albumOutcome int

const (
	albumUnmatched albumOutcome = iota
	albumSaved
	albumChanged
)

func (s *Service) scrapeBatchAlbum(ctx context.Context, repo music.Repository, owner, provider string, album tasks.AlbumRevision) (albumOutcome, error) {
	target, err := repo.MusicAlbumScrapeTarget(ctx, owner, album.ID, provider)
	if err != nil {
		var failure *domain.Error
		if errors.As(err, &failure) && failure.Code == "NOT_FOUND" {
			return albumChanged, nil
		}
		return albumUnmatched, err
	}
	search, err := s.prepareAlbumVerification(ctx, repo, owner, album.ID, provider, target)
	if err != nil {
		return albumUnmatched, err
	}
	var firstFailure error
	for _, match := range search.ranked {
		tracks, err := s.verifiedAlbumTracks(ctx, owner, match, search.evidence, albumTracksTimeout)
		if ctx.Err() != nil {
			return albumUnmatched, ctx.Err()
		}
		if tracks != nil {
			fields := []works.ScrapedField{
				{Field: "albumDetails", PluginID: match.plugin, CandidateToken: domain.NewID(), Item: cloneItem(match.item.Item)},
				{Field: "albumTracks", PluginID: match.plugin, CandidateToken: domain.NewID(), Item: cloneItem(tracks.Item)},
			}
			_, err = repo.SelectAutoMusicAlbumScrapedFields(ctx, owner, album.ID, provider, album.Revision, fields, domain.NewID())
			if err == nil {
				return albumSaved, nil
			}
			var failure *domain.Error
			if !errors.As(err, &failure) {
				return albumUnmatched, err
			}
			switch failure.Code {
			case "NOT_FOUND", "CONFLICT":
				return albumChanged, nil
			case "ALBUM_TRACK_MISMATCH":
				continue
			case "INVALID_ARGUMENT":
				// 当前候选曲目资料无法发布时，继续下一份发行版。
			default:
				return albumUnmatched, err
			}
		}
		if err != nil && firstFailure == nil {
			firstFailure = err
		}
	}
	return albumUnmatched, firstFailure
}
