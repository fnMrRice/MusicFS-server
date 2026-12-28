package works_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/database/sqlite"
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

func TestDiscCueIntervalsAreCheckedAcrossDiscsWithoutReordering(t *testing.T) {
	// 同一文件按用户指定的曲序保存，按时间轴检查区间。允许相接和间隔。
	track := func(n int, start int64, end *int64) works.DiscTrack {
		return works.DiscTrack{Number: n, Source: "image.wav", Title: "Song", Cue: &cuesheet.Segment{StartFrames: start, EndFrames: end}}
	}
	request := works.UpdateRequest{ExpectedRevision: 1, Title: "Album", Discs: []works.AlbumDisc{
		{Number: 1, Tracks: []works.DiscTrack{track(1, 172, nil), track(3, 0, new(int64(75)))}},
		{Number: 2, Tracks: []works.DiscTrack{track(2, 75, new(int64(150)))}},
	}}
	saved, err := works.NormalizeUpdate(request)
	if err != nil || !reflect.DeepEqual(saved.Discs, request.Discs) {
		t.Fatalf("valid intervals or track order lost: %v", err)
	}
	request.Discs[0].Tracks[0].Cue.StartFrames = 1
	*request.Discs[0].Tracks[1].Cue.EndFrames = 125
	if saved.Discs[0].Tracks[0].Cue.StartFrames != 172 || *saved.Discs[0].Tracks[1].Cue.EndFrames != 75 {
		t.Fatal("normalized CUE data aliases the input")
	}
	for name, alter := range map[string]func(*works.DiscTrack){
		"negative":      func(t *works.DiscTrack) { t.Cue.StartFrames = -1 },
		"empty-range":   func(t *works.DiscTrack) { t.Cue.EndFrames = new(t.Cue.StartFrames) },
		"out-of-range":  func(t *works.DiscTrack) { t.Cue.EndFrames = new(int64(cuesheet.MaxSegmentFrames + 1)) },
		"missing-file":  func(t *works.DiscTrack) { t.Source = "" },
		"whole-file":    func(t *works.DiscTrack) { t.Cue = nil },
		"duplicate":     func(t *works.DiscTrack) { t.Cue.StartFrames = 0 },
		"overlap-start": func(t *works.DiscTrack) { t.Cue.StartFrames-- },
		"overlap-end":   func(t *works.DiscTrack) { t.Cue.EndFrames = new(int64(173)) },
		"open-middle":   func(t *works.DiscTrack) { t.Cue.EndFrames = nil },
	} {
		t.Run(name, func(t *testing.T) {
			edit, err := works.NormalizeUpdate(saved)
			if err != nil {
				t.Fatal(err)
			}
			alter(&edit.Discs[1].Tracks[0])
			_, err = works.NormalizeUpdate(edit)
			requireCode(t, err, "INVALID_ARGUMENT")
		})
	}
}

func TestDiscMetadataSurvivesIndependentScraperSelection(t *testing.T) {
	store, _ := workStore(t)
	ctx := t.Context()
	discs := []works.AlbumDisc{
		{Number: 1, Tracks: []works.DiscTrack{{Number: 1, Title: "First", Source: "CD1/01.wav"}}},
		{Number: 2, Tracks: []works.DiscTrack{{Number: 1, Title: "Second", Source: "CD2/01.wav"}}},
	}
	work := createWork(t, store, "alice", works.CreateRequest{ContentType: "cd_album", Title: "Album", Discs: discs})
	field := works.ScrapedField{Field: "albumTracks", PluginID: "fixture", CandidateToken: "candidate", Item: scraper.Item{ID: "item", Title: "Different"}}
	for range 2 {
		revision, err := store.SelectWorkScrapedField(ctx, "alice", work.ID, work.Revision, field, "select-disc-field")
		if err != nil || revision != 2 {
			t.Fatalf("scraped selection or replay failed: %d %v", revision, err)
		}
	}
	detail, err := store.Work(ctx, "alice", work.ID)
	if err != nil || !reflect.DeepEqual(detail.Discs, discs) {
		t.Fatalf("scraper changed manual disc data: %+v %v", detail.Discs, err)
	}
	var raw []byte
	if err := store.DB.QueryRowContext(ctx, "SELECT result FROM idempotency WHERE owner=? AND key=?", "alice", "select-disc-field").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var receipt works.Work
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ID != work.ID || receipt.Revision != detail.Revision || receipt.Discs != nil {
		t.Fatalf("unexpected scraper receipt: %+v %v", receipt, err)
	}
}

func TestDiscMetadataRevisionReplayAndClear(t *testing.T) {
	store, path := workStore(t)
	ctx := t.Context()
	request := works.CreateRequest{
		ContentType: "cd_album", Title: "Album", DiscTOC: "0:75:225",
		Discs: []works.AlbumDisc{{Number: 0, Tracks: []works.DiscTrack{
			{Number: 1, Title: "  Song  ", Composer: "  A  ", Source: "01.flac"},
			{Number: 2, Title: "Ending"},
		}}},
	}
	created := createWork(t, store, "alice", request)
	if track := created.Discs[0].Tracks[0]; track.Title != "Song" || track.Composer != "A" || request.Discs[0].Tracks[0].Title != "  Song  " {
		t.Fatal("track fields were not normalized independently")
	}
	edit := works.UpdateRequest{Title: "Revised", ExpectedRevision: 1, Discs: append(created.Discs, works.AlbumDisc{Number: 2, Tracks: []works.DiscTrack{}})}
	saved, err := store.UpdateWork(ctx, "alice", created.ID, edit, "disc-add-second")
	if err != nil || saved.DiscTOC != "" || !reflect.DeepEqual(saved.Discs, edit.Discs) {
		t.Fatalf("adding a disc: %+v, %v", saved, err)
	}
	summary, err := store.Works(ctx, "alice", works.Query{Limit: 10})
	if err != nil || len(summary) != 1 || summary[0].Discs != nil || summary[0].DiscTOC != "" {
		t.Fatalf("list included stale or oversized data: %+v, %v", summary, err)
	}
	edit.ExpectedRevision, edit.Discs = saved.Revision, nil
	preserved, err := store.UpdateWork(ctx, "alice", created.ID, edit, "disc-preserve")
	if err != nil || !reflect.DeepEqual(preserved.Discs, saved.Discs) || preserved.DiscTOC != "" {
		t.Fatalf("omitted discs changed existing metadata: %+v, %v", preserved, err)
	}
	edit.Discs = []works.AlbumDisc{}
	_, err = store.UpdateWork(ctx, "alice", created.ID, edit, "disc-preserve")
	requireCode(t, err, "CONFLICT")
	edit.ExpectedRevision = preserved.Revision
	cleared, err := store.UpdateWork(ctx, "alice", created.ID, edit, "disc-clear")
	if err != nil || cleared.Discs != nil {
		t.Fatalf("clearing discs: %+v, %v", cleared, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Work(ctx, "alice", created.ID)
	if err != nil || !reflect.DeepEqual(got, cleared) {
		t.Fatalf("clear did not survive reopen: %+v, %v", got, err)
	}
	replay, err := reopened.UpdateWork(ctx, "alice", created.ID, edit, "disc-clear")
	if err != nil || !reflect.DeepEqual(replay, got) {
		t.Fatalf("clear replay changed result: %+v, %v", replay, err)
	}
	other := createWork(t, reopened, "alice", sampleRequest())
	_, err = reopened.UpdateWork(ctx, "alice", other.ID, works.UpdateRequest{Title: "Other", ExpectedRevision: 1, Discs: saved.Discs}, domain.NewID())
	requireCode(t, err, "INVALID_ARGUMENT")
}

func TestDiscMetadataRejectsAmbiguousOrUnsafeSources(t *testing.T) {
	for _, source := range []string{".", "../escape.wav", "a/../b.wav", "/absolute.wav", "C:/music/song.wav", "D:song.wav", "CD1\\track.wav", "track\n.wav", "cd1/one.wav", strings.Repeat("a", 4097)} {
		request := works.UpdateRequest{ExpectedRevision: 1, Title: "X", Discs: []works.AlbumDisc{
			{Number: 1, Tracks: []works.DiscTrack{{Number: 1, Title: "A", Source: "cd1/one.wav"}}},
			{Number: 2, Tracks: []works.DiscTrack{{Number: 1, Title: "B", Source: source}}},
		}}
		_, err := works.NormalizeUpdate(request)
		requireCode(t, err, "INVALID_ARGUMENT")
	}
	for name, alter := range map[string]func(*works.CreateRequest){
		"invalid-type":    func(r *works.CreateRequest) { r.ContentType = "asmr" },
		"single-disc-toc": func(r *works.CreateRequest) { r.DiscTOC = "0:75:225" },
		"duplicate-disc":  func(r *works.CreateRequest) { r.Discs[1].Number = 1 },
		"duplicate-track": func(r *works.CreateRequest) { r.Discs[0].Tracks[1].Number = 1 },
		"missing-tracks":  func(r *works.CreateRequest) { r.Discs[0].Tracks = nil },
		"invalid-cover":   func(r *works.CreateRequest) { r.Discs[0].CoverImage = "data:image/png;base64,YQ==" },
		"too-many-discs":  func(r *works.CreateRequest) { r.Discs = make([]works.AlbumDisc, works.MaxDiscs+1) },
		"too-many-tracks": func(r *works.CreateRequest) { r.Discs[0].Tracks = make([]works.DiscTrack, works.MaxDiscTracks+1) },
	} {
		t.Run(name, func(t *testing.T) {
			request := works.CreateRequest{Title: "X", ContentType: "cd_album", Discs: []works.AlbumDisc{
				{Number: 1, Tracks: []works.DiscTrack{{Number: 1, Title: "A"}, {Number: 2, Title: "B"}}},
				{Number: 2, Tracks: []works.DiscTrack{}},
			}}
			alter(&request)
			_, err := works.NormalizeCreate(request)
			requireCode(t, err, "INVALID_ARGUMENT")
		})
	}
}
