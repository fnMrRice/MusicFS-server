package workpackages

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

func (s *Service) Import(ctx context.Context, owner, workID, previewID, key string) (Package, error) {
	if !works.ValidID(previewID) || !works.ValidID(key) || len(key) < 8 {
		return Package{}, domain.Fail("INVALID_ARGUMENT", "Invalid package import operation")
	}
	work, err := s.works.Work(ctx, owner, workID)
	if err != nil {
		return Package{}, err
	}
	chosen := confirmedSources(work)
	if previous, ok, err := s.repo.ReplayWorkPackage(ctx, owner, workID, previewID, key); err != nil || ok {
		if err == nil {
			err = s.populateTracks(ctx, owner, &previous, chosen)
		}
		return previous, err
	}
	s.mu.Lock()
	pending, ok := s.previews[previewID]
	s.mu.Unlock()
	if !ok || pending.owner != owner || pending.view.WorkID != workID {
		return Package{}, domain.Fail("NOT_FOUND", "Package preview not found")
	}
	if time.Now().After(pending.view.ExpiresAt) {
		return Package{}, domain.Fail("CONFLICT", "Package preview expired; preview again")
	}
	end, err := s.begin()
	if err != nil {
		return Package{}, err
	}
	defer end()
	pkg := pending.view.Package
	// 节点切片在确认时补入观察身份，不能改写供其他重试读取的预览。
	pkg.Nodes = append([]Node{}, pkg.Nodes...)
	lease, err := s.library.HoldRead(ctx, owner, pkg.ProviderID)
	if err != nil {
		return Package{}, err
	}
	defer lease.Close()
	ctx = lease.Context()
	// 观察前后均会比对预览快照，直接传入原快照可少读取一遍远程专辑。
	observations, err := s.library.PackageSourceObservations(ctx, owner, pending.snapshot)
	if err != nil {
		return Package{}, err
	}
	byPath := make(map[string]int, len(pkg.Nodes))
	for i, node := range pkg.Nodes {
		byPath[node.SourcePath] = i
	}
	cueDiscs := map[int]bool{}
	for _, node := range pkg.Nodes {
		if node.Kind == "attachment" && strings.EqualFold(path.Ext(node.Path), ".cue") {
			cueDiscs[discNumber(node.Path)] = true
		}
	}
	bindings := chosen.bindings(pkg)
	for index := range observations {
		observation := &observations[index]
		i, ok := byPath[observation.RelativePath]
		if !ok || pkg.Nodes[i].Kind != "audio" {
			return Package{}, domain.Fail("RESOURCE_CHANGED", "Package audio observation changed")
		}
		if track, matched := bindings[pkg.Nodes[i].Path]; matched {
			if track != nil {
				observation.Title, observation.Composers = discMetadata(track)
			}
		} else if pkg.Kind == "cd_dump" && !cueDiscs[discNumber(pkg.Nodes[i].Path)] {
			number, composer, title := filenameTrack(observation.RelativePath)
			if number != "" && title != "" {
				if observation.Title == nil || *observation.Title == "" {
					observation.Title = &title
				}
				if composer != "" && len(observation.Composers) == 0 {
					observation.Composers = []string{composer}
				}
			}
		}
		pkg.Nodes[i].ExternalID = observation.ExternalID
		pkg.Nodes[i].MIME = observation.MIME
	}
	input := Publication{Package: pkg, ExpectedWorkRevision: pending.workRevision, ExpectedPackageRevision: pkg.Revision, Observations: observations}
	if err = ValidatePublication(input); err != nil {
		return Package{}, err
	}
	result, err := s.repo.PublishWorkPackage(ctx, owner, input, previewID, key)
	if err != nil {
		return Package{}, err
	}
	s.mu.Lock()
	delete(s.previews, previewID)
	s.mu.Unlock()
	err = s.populateTracks(ctx, owner, &result, chosen)
	return result, err
}
