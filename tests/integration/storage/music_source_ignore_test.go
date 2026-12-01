package storage_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/metadata/matching"
)

func TestMusicSourceIgnoreSplitsVersionsAndRestores(t *testing.T) {
	s, _, tracks := matchingFixture(t, 2)
	ctx := t.Context()
	first, second := tracks[0].ID, tracks[1].ID
	linked, err := s.ManualLink(ctx, "admin", matching.LinkRequest{SourceTrackIDs: []string{first, second}}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SetDefaultSource(ctx, "admin", matching.DefaultSourceRequest{ExpectedRevision: linked.Revision, RecordingID: *linked.RecordingID, SourceTrackID: &first}, domain.NewID())
	if err != nil {
		t.Fatal(err)
	}
	assertPage := func(ignored bool, wanted string, count int) string {
		t.Helper()
		page, err := s.MusicTracks(ctx, "admin", music.Query{Limit: 1, IgnoredOnly: ignored})
		if err != nil || page.NextAfter != nil {
			t.Fatal(page, err)
		}
		if count == 0 {
			if len(page.Items) != 0 {
				t.Fatal("unexpected tracks", page)
			}
		} else {
			if len(page.Items) != 1 || len(page.Items[0].Sources) != count {
				t.Fatal("incorrect source count", page)
			}
			selected := page.Items[0].SelectedSource
			if selected == nil || selected.ID != wanted || len(selected.Versions) != count {
				t.Fatal("incorrect representative or version count", selected)
			}
			if count == 1 && (page.Items[0].Sources[0].SourceTrackID != wanted || selected.Versions[0].ID != wanted) {
				t.Fatal("wrong source in filtered recording", page)
			}
		}
		return page.LibraryRevision
	}
	assertPage(false, first, 2)
	key := domain.NewID()
	if err := s.SetMusicSourceIgnored(ctx, "admin", first, true, key); err != nil {
		t.Fatal(err)
	}
	rev := assertPage(false, second, 1)
	assertPage(true, first, 1)
	if _, err := s.FindTrack(ctx, "admin", first); err == nil {
		t.Fatal("ignored source remained accessible")
	}
	if err := s.SetMusicSourceIgnored(ctx, "admin", first, true, domain.NewID()); err != nil || rev != assertPage(false, second, 1) {
		t.Fatal("unchanged visibility advanced revision", err)
	}
	if err := s.SetMusicSourceIgnored(ctx, "bob", second, true, domain.NewID()); err == nil {
		t.Fatal("wrong owner changed source visibility")
	}
	if err := s.SetMusicSourceIgnored(ctx, "admin", second, true, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	assertPage(false, "", 0)
	assertPage(true, first, 2)
	if err := s.SetMusicSourceIgnored(ctx, "admin", first, false, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMusicSourceIgnored(ctx, "admin", first, true, key); err != nil {
		t.Fatal(err)
	}
	assertPage(false, first, 1)
	assertPage(true, second, 1)
}

func TestIgnoredOnlyIncludesHiddenWorkAudioAfterReimport(t *testing.T) {
	s := visibilityStore(t)
	ctx := t.Context()
	observation := visibilityObservation("audio", "work/audio.wav", "Artist", "", "", "wav")
	p, input := visibilityPackage(t, s, "admin", "local", "asmr", "directory", observation)
	id := p.Nodes[1].SourceTrackID
	if err := s.SetMusicSourceIgnored(ctx, "admin", id, true, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	input.ExpectedPackageRevision = p.Revision
	if _, err := s.PublishWorkPackage(ctx, "admin", input, domain.NewID(), domain.NewID()); err != nil {
		t.Fatal(err)
	}
	page, err := s.MusicTracks(ctx, "admin", music.Query{Limit: 10, IgnoredOnly: true})
	if err != nil || len(page.Items) != 1 || page.Items[0].SelectedSource == nil || page.Items[0].SelectedSource.ID != id {
		t.Fatal("ignored work audio disappeared on reimport", page, err)
	}
	if err := s.SetMusicSourceIgnored(ctx, "admin", id, false, domain.NewID()); err != nil {
		t.Fatal(err)
	}
	for _, ignored := range []bool{false, true} {
		page, err := s.MusicTracks(ctx, "admin", music.Query{Limit: 10, IgnoredOnly: ignored})
		if err != nil || len(page.Items) != 0 {
			t.Fatal("restoring hidden work audio exposed it outside its work", page, err)
		}
	}
}
