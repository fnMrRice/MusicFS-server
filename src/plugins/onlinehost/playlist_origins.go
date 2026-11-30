package onlinehost

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

type PlaylistOriginReader interface {
	PlaylistAddedFrom(context.Context, string, playlists.RemoteRef, map[string]int64) (map[string]playlists.AddedFrom, error)
}

func WithPlaylistOrigins(reader PlaylistOriginReader) func(*Service) {
	return func(s *Service) { s.playlistOrigins = reader }
}

// 只按当前账号、歌单和本次加入时间读取出处，沿用页面的观察顺序，不污染平台缓存。
func (s *Service) fillPlaylistOrigins(ctx context.Context, owner, instance string, scope playlistScope, page *online.PlaylistTracksPage, entries []online.PlaylistEntry) error {
	if s.playlistOrigins == nil || scope.account == "" {
		return nil
	}
	ref := playlists.RemoteRef{InstanceID: instance, AccountID: scope.account, ExternalID: page.Playlist.ExternalID}
	for start := 0; start < len(entries); {
		members := make(map[string]int64)
		end := start
		for ; end < len(entries); end++ {
			e := entries[end]
			if e.AddedAtMS <= 0 {
				continue
			}
			// 同一首歌的不同加入时间属于不同成员，分批查找并保留每次出现的位置。
			if stamp, found := members[e.ExternalTrackID]; found && stamp != e.AddedAtMS {
				break
			}
			members[e.ExternalTrackID] = e.AddedAtMS
		}
		if len(members) != 0 {
			origins, err := s.playlistOrigins.PlaylistAddedFrom(ctx, owner, ref, members)
			if err != nil {
				return err
			}
			for i := start; i < end; i++ {
				e := entries[i]
				if origin, ok := origins[e.ExternalTrackID]; ok && e.AddedAtMS > 0 {
					page.Items[i].AddedFrom = &origin
				}
			}
		}
		start = end
	}
	return nil
}
