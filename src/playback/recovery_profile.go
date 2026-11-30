package playback

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
	"github.com/fnMrRice/MusicFS-server/src/plugins/codecsettings"
)

func (s *Service) recoveryProfileForSession(ctx context.Context, owner string, a *session) (timeline.Profile, error) {
	processor, _ := s.audioSnapshot()
	if processor.DeploymentIdentityValue() != a.processor.DeploymentIdentityValue() {
		return timeline.Profile{}, domain.Fail("UNSUPPORTED", "Audio deployment changed after playback creation")
	}
	output, err := codecsettings.DecodeOutput(ctx, s.repo, owner, processor.AudioDecoder().PluginID)
	if err != nil {
		return timeline.Profile{}, err
	}
	return recoveryProfile(a.processor, output)
}
