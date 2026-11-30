package storage_test

import (
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

func TestPlaylistOriginalAdditionSurvivesEditAndIndependentHiding(t *testing.T) {
	s, _, tracks := matchingFixture(t, 1)
	ctx := t.Context()
	binding := localBinding(tracks[0].ID, tracks[0].ID)
	search := &playlists.AddedFrom{Kind: "search", Query: "现场版"}
	artist := &playlists.AddedFrom{Kind: "artist", Name: "Artist"}
	binding.Entries[0].AddedFrom, binding.Entries[1].AddedFrom = search, artist
	p := playlistCreate(t, s, "admin", "Origins", binding)
	first := playlistBuild(t, s, "admin", p)
	if len(first.Entries) != 1 || !reflect.DeepEqual(first.Entries[0].AddedFrom, search) {
		t.Fatalf("unexpected original view %+v", first.Entries)
	}
	before := p.Bindings[0].Entries[0]
	edit := playlists.EditPlaylistRequest{Name: "Renamed", ExpectedRevision: 1, Bindings: p.Bindings}
	edit.Bindings[0].Entries[0].AddedFrom = artist
	_, err := s.EditPlaylist(ctx, "admin", p.ID, edit, domain.NewID())
	matchingError(t, err, "CONFLICT")
	edit.Bindings[0].Entries[0].AddedFrom = nil
	p, err = s.EditPlaylist(ctx, "admin", p.ID, edit, domain.NewID())
	if err != nil || !reflect.DeepEqual(p.Bindings[0].Entries[0].AddedFrom, search) {
		t.Fatal("edit lost original page", err)
	}
	_, err = s.HidePlaylistSource(ctx, "admin", p.ID, playlists.HideRequest{Scope: "entry", Source: before.Source, BindingPath: []string{p.Bindings[0].ID}, EntryID: &before.ID}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	second := playlistBuild(t, s, "admin", p)
	if len(second.Entries) != 1 || second.Entries[0].Hidden || !reflect.DeepEqual(second.Entries[0].AddedFrom, artist) ||
		len(second.Entries[0].Provenance) != 2 || !reflect.DeepEqual(second.Entries[0].Provenance[0].AddedFrom, search) {
		t.Fatalf("unexpected visible contribution %+v", second.Entries)
	}
	prior, err := s.PlaylistSnapshot(ctx, "admin", p.ID, first.Revision)
	if err != nil || !reflect.DeepEqual(prior, first) {
		t.Fatal("historical view changed", err)
	}
}
