package storage_test

import (
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
)

func playlistMatchLocal() library.Observation {
	o := catalogLocal("local-copy", "First Light")
	o.Artists = []string{"Local singer"}
	o.Composers = []string{"A. Mori", "M. Chen"}
	o.Album = playlistString("Local edition")
	o.AlbumNames = []string{"Piano Works", "Live collection"}
	o.ProbeStatus = "succeeded"
	return o
}

func playlistMatchOnline() online.Track {
	o := catalogOnline("428", "First Light")
	o.Artists = []string{"Online singer"}
	o.Composers = []string{"F. Yang", "M. Chen"}
	o.Album = "Online edition"
	o.AlbumNames = []string{"Remasters", "Piano Works"}
	return o
}

func expectPlaylistAddition(t *testing.T, s *sqlite.Store, target playlists.RemoteRef, want string) {
	t.Helper()
	ctx := t.Context()
	next, err := s.NextPlaylistAddition(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want != "" {
		if next == nil || next.TrackID != want || next.RemoteRef != target || next.Owner != "admin" {
			t.Fatalf("unexpected addition: %+v, want %v track %q", next, target, want)
		}
		if err = s.FinishPlaylistAddition(ctx, next.ID, "", 0); err != nil {
			t.Fatal(err)
		}
		next, err = s.NextPlaylistAddition(ctx)
	}
	if err != nil || next != nil {
		t.Fatalf("unexpected remaining addition: %+v %v", next, err)
	}
}

func TestPlaylistLinkSelectionMatchesTitleComposerAndAlbum(t *testing.T) {
	for _, tc := range []struct {
		name         string
		change       func(*library.Observation, *online.Track)
		manualGroup  bool
		manualAlbum  bool
		otherCatalog bool
		want         string
	}{
		{name: "one shared composer and one shared album", want: "428"},
		{name: "primary album matches an alternate album", change: func(local *library.Observation, _ *online.Track) {
			local.Album, local.AlbumNames = playlistString("Piano Works"), nil
		}, want: "428"},
		{name: "album assigned in the library", manualAlbum: true, change: func(local *library.Observation, _ *online.Track) {
			local.AlbumNames = nil
		}, want: "428"},
		{name: "different title", change: func(_ *library.Observation, remote *online.Track) {
			remote.Title = "First Light (Live)"
		}},
		{name: "shared singer cannot replace composer", change: func(local *library.Observation, remote *online.Track) {
			remote.Artists, remote.Composers = local.Artists, []string{"P. Lee"}
		}},
		{name: "different albums", change: func(_ *library.Observation, remote *online.Track) {
			remote.AlbumNames = []string{"Another collection"}
		}},
		{name: "no local composer", change: func(local *library.Observation, _ *online.Track) {
			local.Composers = nil
		}},
		{name: "no local album", change: func(local *library.Observation, _ *online.Track) {
			local.Album, local.AlbumNames = nil, nil
		}},
		{name: "no online album", change: func(_ *library.Observation, remote *online.Track) {
			remote.Album, remote.AlbumNames = "", nil
		}},
		{name: "manual grouping does not override conflicting composers", manualGroup: true, change: func(_ *library.Observation, remote *online.Track) {
			remote.Composers = []string{"S. Lin"}
		}},
		{name: "matching metadata exists only on another platform", otherCatalog: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s := t.Context(), catalogStore(t)
			observation, remote := playlistMatchLocal(), playlistMatchOnline()
			if tc.change != nil {
				tc.change(&observation, &remote)
			}
			// 在线来源先入库，避免扫描准备过程自动归组。
			instance := "netease"
			if tc.otherCatalog {
				instance = "other-platform"
			}
			source, err := s.PublishOnlineTrack(ctx, "admin", instance, remote)
			if err != nil {
				t.Fatal(err)
			}
			local := publishEvidenceTracks(t, s, observation)[0]
			expectCatalogGroup(t, s, source.ID, "")
			if tc.manualAlbum {
				album, err := s.SaveMusicAlbum(ctx, "admin", "", 0, music.AlbumFields{Name: "Piano Works"}, "create-album")
				if err != nil {
					t.Fatal(err)
				}
				track, err := s.MusicTrack(ctx, "admin", local.ID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.SaveMusicTrack(ctx, "admin", track.ID, track.Revision, music.TrackInput{
					TrackFields: track.TrackFields, ArtistNames: observation.Artists, AlbumIDs: []string{album.ID},
				}, "assign-album")
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.manualGroup {
				if _, err := s.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: []string{local.ID, source.ID}}, "group-sources"); err != nil {
					t.Fatal(err)
				}
			}
			p := playlistCreate(t, s, "admin", "Local playlist")
			b := remoteBinding()
			b.AccountID = "account"
			if _, err := s.LinkPlaylist(ctx, "admin", b, p.ID); err != nil {
				t.Fatal(err)
			}
			request := playlists.AppendSelectionRequest{
				ExpectedRevision: p.RuleRevision,
				Selection:        library.TrackSelection{SourceTrackIDs: []string{local.ID}},
			}
			for range 2 {
				result, err := s.AppendPlaylistSelection(ctx, "admin", p.ID, request, "append-local")
				if err != nil || result.Count != 1 {
					t.Fatalf("failed to add local selection: %+v %v", result, err)
				}
			}
			song, err := s.MusicTrackForSource(ctx, "admin", local.ID)
			if err != nil {
				t.Fatal(err)
			}
			p, err = s.Playlist(ctx, "admin", p.ID)
			if err != nil || len(p.Bindings) != 1 || len(p.Bindings[0].Entries) != 1 ||
				!reflect.DeepEqual(p.Bindings[0].Entries[0].Source, playlists.SourceRef{TrackID: &song.ID}) {
				t.Fatalf("wrong local playlist membership: %+v %v", p.Bindings, err)
			}
			expectPlaylistAddition(t, s, b.RemoteRef, tc.want)
		})
	}
}

func TestPlaylistLinkMatchesFromSelectedSourceOfRecording(t *testing.T) {
	ctx, s := t.Context(), catalogStore(t)
	remote := playlistMatchOnline()
	source := catalogPublish(t, s, remote)
	other, err := s.PublishOnlineTrack(ctx, "admin", "other-platform", online.Track{
		ExternalID: "99", Title: remote.Title, Album: "Piano Works", Composers: []string{"M. Chen"},
	})
	if err != nil {
		t.Fatal(err)
	}
	local := publishEvidenceTracks(t, s, playlistMatchLocal())[0]
	group, err := s.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: []string{local.ID, source.ID, other.ID}}, "combine-versions")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SetDefaultSource(ctx, "admin", matching.DefaultSourceRequest{
		ExpectedRevision: group.Revision, RecordingID: *group.RecordingID, SourceTrackID: &local.ID,
	}, "prefer-local-playback")
	if err != nil {
		t.Fatal(err)
	}
	remoteRows, err := s.EnsurePlaylistTrackSources(ctx, "admin", "other-platform", "other-account", []online.TrackLookup{{ExternalID: "99", Track: &online.Track{ExternalID: "99", Title: remote.Title, Composers: remote.Composers, Album: remote.Album}}})
	if err != nil {
		t.Fatal(err)
	}
	// 在线浏览页也可以直接添加尚未入库的来源。
	browsed := remote
	browsed.ExternalID = "567"
	browsedRows, err := s.EnsurePlaylistTrackSources(ctx, "admin", "other-platform", "other-account",
		[]online.TrackLookup{{ExternalID: browsed.ExternalID, Track: &browsed}})
	if err != nil {
		t.Fatal(err)
	}
	p := playlistCreate(t, s, "admin", "Local playlist")
	b := remoteBinding()
	b.AccountID = "account"
	if _, err = s.LinkPlaylist(ctx, "admin", b, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []playlists.SourceRef{
		{TrackID: group.RecordingID},
		{SourceTrackID: &local.ID},
		{RemoteSourceID: &remoteRows[0].ID},
		{RemoteSourceID: &browsedRows[0].ID},
	} {
		binding := playlists.PlaylistBinding{Kind: "local", Entries: []playlists.LocalEntry{{Source: ref}}}
		p, err = s.EditPlaylist(ctx, "admin", p.ID, playlists.EditPlaylistRequest{
			ExpectedRevision: p.RuleRevision, Name: p.Name, Bindings: append(p.Bindings, binding),
		}, domain.NewID())
		if err != nil {
			t.Fatal(err)
		}
		expectPlaylistAddition(t, s, b.RemoteRef, remote.ExternalID)
	}
	b.ExternalID = "456"
	if _, err = s.LinkPlaylist(ctx, "admin", b, personal.Favorites); err != nil {
		t.Fatal(err)
	}
	favorite, err := s.PutFavorite(ctx, "admin", *group.RecordingID)
	if err != nil || favorite.ForcedSourceID != nil || favorite.Track.ID != local.ID {
		t.Fatalf("favorite lost its local playback source: %+v %v", favorite, err)
	}
	expectPlaylistAddition(t, s, b.RemoteRef, remote.ExternalID)
}
