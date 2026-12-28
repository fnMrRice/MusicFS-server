package workpackages_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	_ "github.com/fnMrRice/MusicFS-server/plugins/decoder/ffmpeg" // 注册 WAV 和 FLAC 的文件头识别器。
	scraperlocal "github.com/fnMrRice/MusicFS-server/plugins/scraper/local"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const cdProvider = "432664dc-7106-5acd-8df7-88c9d0d9baef"

func cdServices(t *testing.T, root string, artwork workpackages.EmbeddedArtwork) (*sqlite.Store, *works.Service, *workpackages.Service) {
	t.Helper()
	ctx := t.Context()
	worker, err := pluginhost.Start(ctx, pluginhost.Config{
		PluginID: cdalbum.PluginID, UserID: "admin", InstanceID: cdProvider, StateDir: t.TempDir(),
		Roots: []sourceaccess.RootConfig{{ID: "music", Path: root}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { worker.Close() })
	config := worker.Manifest.Configuration
	runtime := library.Runtime{ID: cdProvider, Owner: "admin", Name: "CD", Worker: worker, ConfigRevision: "1",
		Configuration: config, ImportDefaults: config.ImportDefaults, RootNames: map[string]string{"music": "CD"}}
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	registry, err := contenttypes.New(contenttypes.Plugin{
		Descriptor: cdalbum.Descriptor(), History: cdalbum.History, Organizer: cdalbum.PackageOrganizer(), DedicatedSource: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	records := works.New(store, registry)
	lib := library.New(store, jobs.New(store), []library.Runtime{runtime}, nil)
	packages := workpackages.New(store, records, lib, registry, artwork)
	return store, records, packages
}

func TestCDDiscSourcesAndPackageProjection(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	input := workpackages.Selection{ProviderID: cdProvider, RootID: "music", Path: "Album", Kind: "cd_dump"}
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	// 前两碟都有第 01 轨，第一碟的 CUE 写 WAV，实际只保留了 FLAC。
	files := map[string][]byte{
		"Disc 1/01.flac": testkit.ScraperFLAC(),
		"Disc 1/album.cue": []byte(`FILE "01.wav" WAVE
 TRACK 01 AUDIO
 TITLE "First"
 INDEX 01 00:00:00
`),
		"Disc 2/FLAC/01.flac":    testkit.ScraperFLAC(),
		"Disc 2/WAV/01.wav":      wave,
		"Disc 2/front.jpg":       testkit.ScraperJPEG(),
		"Disc 3/image.wav":       wave,
		"Disc 3/FLAC/image.flac": testkit.ScraperFLAC(),
		"Disc 3/bonus.wav":       wave,
		"Disc 3/album.cue": []byte(`FILE "image.wav" WAVE
 TRACK 03 AUDIO
 TITLE "Part one"
 INDEX 01 00:00:00
 TRACK 08 AUDIO
 TITLE "Part two"
 INDEX 00 00:00:63
 INDEX 01 00:01:01
FILE "bonus.flac" WAVE
 TRACK 09 AUDIO
 TITLE "Trimmed"
 INDEX 01 00:00:05
`),
		"Disc 3/other.cue": []byte(`FILE "FLAC/image.flac" WAVE
 TRACK 01 AUDIO
 TITLE "Other encoding"
 INDEX 01 00:00:00
`),
		"Disc 4/01.wav":       wave,
		"Disc 4/FLAC/02.flac": testkit.ScraperFLAC(),
		"FLAC/Disc 4/02.flac": testkit.ScraperFLAC(),
		"Disc 4/album.cue": []byte(`FILE "missing.wav" WAVE
 TRACK 01 AUDIO
 TITLE "Missing"
 INDEX 01 00:00:00
FILE "02.wav" WAVE
 TRACK 02 AUDIO
 TITLE "Ambiguous"
 INDEX 01 00:00:00
FILE "01.wav" WAVE
 TRACK 03 AUDIO
 TITLE "Out of range"
 INDEX 01 1440:00:01
`),
	}
	for name, data := range files {
		file := filepath.Join(root, input.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, records, packages := cdServices(t, root, scraperlocal.EmbeddedArtwork)
	draft, err := packages.InspectCDAlbum(ctx, "admin", input)
	if err != nil {
		t.Fatal(err)
	}
	if draft.CoverImage != "" {
		t.Error("second disc artwork became the album cover")
	}
	if len(draft.Discs) != 4 {
		t.Fatalf("got %d discs, want 4: %q", len(draft.Discs), draft.Description)
	}
	if draft.Discs[0].CoverImage != "" || draft.Discs[1].CoverImage == "" {
		t.Error("front.jpg must belong to the second disc only")
	}
	for i, count := range []int{1, 1, 3, 3} {
		d := draft.Discs[i]
		if d.Number != i+1 || len(d.Tracks) != count {
			t.Fatalf("unexpected disc %d: %+v", d.Number, d.Tracks)
		}
	}
	first, second := &draft.Discs[0].Tracks[0], &draft.Discs[1].Tracks[0]
	if first.Title != "First" || first.Source != "Disc 1/01.flac" || first.Number != 1 || second.Number != 1 || first.Cue != nil || second.Cue != nil {
		t.Errorf("incorrect CUE source or numbering: %+v %+v", first, second)
	}
	// INDEX 00 的前间隙属于前一轨，且 FILE 切换后时间轴重新起算。
	parts := draft.Discs[2].Tracks
	for i, number := range []int{3, 8, 9} {
		if parts[i].Number != number || parts[i].Cue == nil {
			t.Fatalf("missing segment at track %d: %+v", number, parts[i])
		}
	}
	if parts[0].Source != "Disc 3/image.wav" || parts[1].Source != parts[0].Source || parts[2].Source != "Disc 3/bonus.wav" ||
		parts[0].Cue.StartFrames != 0 || parts[0].Cue.EndFrames == nil || *parts[0].Cue.EndFrames != 76 ||
		parts[1].Cue.StartFrames != 76 || parts[1].Cue.EndFrames != nil || parts[2].Cue.StartFrames != 5 || parts[2].Cue.EndFrames != nil {
		t.Fatalf("wrong file or interval: %+v", parts)
	}
	for _, track := range draft.Discs[3].Tracks {
		if track.Source != "" || track.Cue != nil {
			t.Errorf("unexpected file binding on disc 4: %+v", track)
		}
	}
	parts[1].Composer = "Segment composer"
	second.Title, second.Composer = "Selected", "Composer"
	// 两个同名 FLAC 无法自动区分，用户明确绑定后只更新选中的文件。
	draft.Discs[3].Tracks[1].Source = "Disc 4/FLAC/02.flac"
	work, err := records.CreateWork(ctx, "admin", works.CreateRequest{
		ContentType: cdalbum.TypeID, Title: draft.Title, Discs: draft.Discs,
	}, "cd-work-create")
	if err != nil {
		t.Fatal(err)
	}
	preview, err := packages.Preview(ctx, "admin", work.ID, input)
	if err != nil || preview.Counts.Audio != 9 {
		t.Fatalf("unexpected preview: %+v %v", preview.Counts, err)
	}
	for _, n := range preview.Package.Nodes {
		if n.SourceTrackID != "" || n.Track != nil {
			t.Fatalf("preview published source %q", n.Path)
		}
	}
	imported, err := packages.Import(ctx, "admin", work.ID, preview.ID, "cd-disc-import")
	if err != nil {
		t.Fatal(err)
	}
	versions := []string{"Disc 2/FLAC/01.flac", "Disc 2/WAV/01.wav"}
	images := []string{"Disc 3/image.wav", "Disc 3/FLAC/image.flac", "Disc 3/bonus.wav"}
	segmentTitles := []string{"Part one", "Part two", "Trimmed", "Renamed segment", "Missing", "Ambiguous", "Out of range"}
	check := func(p workpackages.Package, title, composer string) {
		t.Helper()
		for _, name := range versions {
			n := nodeAt(t, p, name)
			if n.Track == nil || n.Track.ID != n.SourceTrackID || n.Track.Title == nil || *n.Track.Title != title ||
				!slices.Equal(n.Track.Composers, []string{composer}) {
				t.Errorf("wrong version metadata at %q: %+v", name, n.Track)
			}
		}
		if n := nodeAt(t, p, "Disc 1/01.flac"); n.Track == nil || n.Track.Title == nil || *n.Track.Title != "First" {
			t.Errorf("disc one lost its independent title: %+v", n.Track)
		}
		if n := nodeAt(t, p, "Disc 4/FLAC/02.flac"); n.Track == nil || n.Track.Title == nil || *n.Track.Title != "Ambiguous" {
			t.Error("explicit binding was lost among duplicate encodings")
		}
		for _, name := range slices.Concat(images, []string{"Disc 4/01.wav", "FLAC/Disc 4/02.flac"}) {
			n := nodeAt(t, p, name)
			if n.Track == nil || n.Track.Title != nil && slices.Contains(segmentTitles, *n.Track.Title) || slices.Contains(n.Track.Composers, "Segment composer") {
				t.Errorf("CUE metadata leaked to file %q: %+v", name, n.Track)
			}
		}
	}
	check(imported, "Selected", "Composer")
	// 作品编辑只改变包内展示，保留每种编码原有的来源身份和共享曲库记录。
	before := map[string]library.Track{}
	all := slices.Concat(versions, images)
	for _, name := range all {
		id := nodeAt(t, imported, name).SourceTrackID
		track, err := store.FindTrack(ctx, "admin", id)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(images, name) && (track.Title != nil && slices.Contains(segmentTitles, *track.Title) || slices.Contains(track.Composers, "Segment composer")) {
			t.Errorf("segment metadata persisted to shared source %q", name)
		}
		before[id] = track
	}
	if len(before) != len(all) {
		t.Fatal("different audio files shared a source identity")
	}
	second.Title, second.Composer, second.Number = "Edited", "New composer", 7
	parts[1].Title = "Renamed segment"
	_, err = records.UpdateWork(ctx, "admin", work.ID, works.UpdateRequest{
		ExpectedRevision: work.Revision, Title: work.Title, Discs: draft.Discs,
	}, "cd-work-edit")
	if err != nil {
		t.Fatal(err)
	}
	list, err := packages.List(ctx, "admin", work.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected one package, got %d: %v", len(list), err)
	}
	check(list[0], "Edited", "New composer")
	replay, err := packages.Import(ctx, "admin", work.ID, preview.ID, "cd-disc-import")
	if err != nil || replay.ID != imported.ID || replay.Revision != imported.Revision {
		t.Fatalf("replayed import lost package identity: %v", err)
	}
	check(replay, "Edited", "New composer")
	for _, name := range all {
		n := nodeAt(t, list[0], name)
		old := nodeAt(t, imported, name)
		if n.ID != old.ID || n.SourceTrackID != old.SourceTrackID || n.AssetID != old.AssetID {
			t.Errorf("work edit changed source identity for %q", name)
		}
		track, err := store.FindTrack(ctx, "admin", n.SourceTrackID)
		if err != nil || !reflect.DeepEqual(before[n.SourceTrackID], track) {
			t.Errorf("work edit changed shared source %q: %v", name, err)
		}
		data, err := os.ReadFile(filepath.Join(root, input.Path, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(data, files[name]) {
			t.Errorf("work edit changed audio file %q: %v", name, err)
		}
	}
	if err := records.DeleteWork(ctx, "admin", work.ID); err != nil {
		t.Fatal(err)
	}
	_, err = packages.List(ctx, "admin", work.ID)
	requireCode(t, err, "NOT_FOUND")
	_, err = packages.Import(ctx, "admin", work.ID, preview.ID, "cd-disc-import")
	requireCode(t, err, "NOT_FOUND")
	for id := range before {
		if _, err := store.FindTrack(ctx, "admin", id); err != nil {
			t.Errorf("deleting a work removed its shared source: %v", err)
		}
	}
}
