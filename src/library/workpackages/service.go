package workpackages

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

type Source struct {
	ProviderID string       `json:"providerInstanceId"`
	Name       string       `json:"name"`
	Roots      []SourceRoot `json:"roots"`
}
type SourceRoot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Selection struct {
	ProviderID string `json:"providerInstanceId"`
	RootID     string `json:"rootId"`
	Path       string `json:"path"`
	Kind       string `json:"kind"`
}
type Counts struct {
	Directories int `json:"directories"`
	Audio       int `json:"audio"`
	Attachments int `json:"attachments"`
}
type Preview struct {
	ID        string    `json:"previewId"`
	WorkID    string    `json:"workId"`
	ExpiresAt time.Time `json:"expiresAt"`
	Package   Package   `json:"package"`
	Counts    Counts    `json:"counts"`
	Warnings  []string  `json:"warnings"`
}
type pendingPreview struct {
	view         Preview
	owner        string
	workRevision int64
	snapshot     library.PackageSnapshot
}

// EmbeddedArtwork 只接收已授权的只读音频，不持有句柄。
type EmbeddedArtwork func(context.Context, io.ReaderAt, int64) []byte

type Service struct {
	repo            Repository
	works           works.Repository
	library         *library.Service
	types           *contenttypes.Registry
	embeddedArtwork EmbeddedArtwork
	mu              sync.Mutex
	previews        map[string]pendingPreview
	operations      chan struct{}
}

func New(repo Repository, records works.Repository, sources *library.Service, types *contenttypes.Registry, artwork EmbeddedArtwork) *Service {
	return &Service{
		repo: repo, works: records, library: sources, types: types, embeddedArtwork: artwork,
		previews: map[string]pendingPreview{}, operations: make(chan struct{}, 4),
	}
}

func (s *Service) Sources(ctx context.Context, owner, workID string) ([]Source, error) {
	work, err := s.works.Work(ctx, owner, workID)
	if err != nil {
		return nil, err
	}
	return s.sources(ctx, owner, work.ContentType), nil
}

func (s *Service) DraftSources(ctx context.Context, owner string) []Source {
	return s.sources(ctx, owner, "cd_album")
}

func (s *Service) sources(ctx context.Context, owner, contentType string) []Source {
	result := []Source{}
	for _, provider := range s.library.Providers(ctx, owner) {
		if s.types.OrganizerFor(contentType, provider.Plugin) == nil {
			continue
		}
		if !slices.Contains(provider.Capabilities, "library.packages") || provider.Availability != "available" {
			continue
		}
		roots := []SourceRoot{}
		for _, root := range provider.Roots {
			roots = append(roots, SourceRoot{ID: root.ID, Name: root.Name})
		}
		if len(roots) > 0 {
			result = append(result, Source{ProviderID: provider.ID, Name: provider.Name, Roots: roots})
		}
	}
	return result
}

func (s *Service) Browse(ctx context.Context, owner, workID string, input Selection) (library.PackageDirectories, error) {
	work, err := s.works.Work(ctx, owner, workID)
	if err != nil {
		return library.PackageDirectories{}, err
	}
	return s.browse(ctx, owner, work.ContentType, input)
}

func (s *Service) DraftDirectories(ctx context.Context, owner string, input Selection) (library.PackageDirectories, error) {
	return s.browse(ctx, owner, "cd_album", input)
}

func (s *Service) browse(ctx context.Context, owner, contentType string, input Selection) (library.PackageDirectories, error) {
	if _, err := s.validateSource(owner, contentType, input); err != nil {
		return library.PackageDirectories{}, err
	}
	return s.library.BrowsePackageDirectories(ctx, owner, input.ProviderID, input.RootID, input.Path)
}

func (s *Service) validateSource(owner, contentType string, input Selection) (contenttype.PackageOrganizer, error) {
	if err := validateLocation(input); err != nil {
		return nil, err
	}
	provider, exists := s.library.Runtime(input.ProviderID)
	if exists && provider.Owner == owner {
		if organizer := s.types.OrganizerFor(contentType, provider.Plugin); organizer != nil {
			return organizer, nil
		}
	}
	return nil, domain.Fail("NOT_FOUND", "Package source not found for this library")
}

func (s *Service) List(ctx context.Context, owner, workID string) ([]Package, error) {
	work, err := s.works.Work(ctx, owner, workID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.WorkPackages(ctx, owner, workID)
	if err != nil {
		return nil, err
	}
	chosen := confirmedSources(work)
	for i := range items {
		if err = s.populateTracks(ctx, owner, &items[i], chosen); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (s *Service) populateTracks(ctx context.Context, owner string, pkg *Package, chosen cdSources) error {
	pkg.Nodes = slices.Clone(pkg.Nodes)
	sources := make([]string, 0, len(pkg.Nodes))
	for _, node := range pkg.Nodes {
		if node.Kind == "audio" {
			sources = append(sources, node.SourceTrackID)
		}
	}
	if len(sources) == 0 {
		return nil
	}
	ignored, err := s.repo.IgnoredPackageSources(ctx, owner, sources)
	if err != nil {
		return err
	}
	if len(ignored) > 0 {
		hidden := make(map[string]bool, len(ignored))
		for _, id := range ignored {
			hidden[id] = true
		}
		pkg.Nodes = slices.DeleteFunc(pkg.Nodes, func(node Node) bool { return hidden[node.SourceTrackID] })
	}
	bindings := chosen.bindings(*pkg)
	for i := range pkg.Nodes {
		node := &pkg.Nodes[i]
		node.Track = nil
		if node.Kind != "audio" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		track, err := s.library.Track(ctx, owner, node.SourceTrackID)
		if err != nil {
			var failure *domain.Error
			if !errors.As(err, &failure) || failure.Code != "NOT_FOUND" {
				return err
			}
			continue
		}
		if err == nil && track.AssetID == node.AssetID && track.Version == node.Version {
			if metadata := bindings[node.Path]; metadata != nil {
				track.Title, track.Composers = discMetadata(metadata)
			}
			node.Track = &track
		}
	}
	return nil
}

func validateLocation(input Selection) error {
	if !works.ValidID(input.ProviderID) || !works.ValidID(input.RootID) || !ValidPath(input.Path, true) {
		return domain.Fail("INVALID_ARGUMENT", "Invalid package selection")
	}
	return nil
}

func (s *Service) begin() (func(), error) {
	select {
	case s.operations <- struct{}{}:
		return func() { <-s.operations }, nil
	default:
		return nil, domain.Fail("RATE_LIMITED", "Too many package operations")
	}
}
