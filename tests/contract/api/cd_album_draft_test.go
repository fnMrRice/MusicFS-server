package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestCDAlbumDraftReadsOnlyDedicatedProviderBeforeCreatingWork(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	const prefix = "/cd-album-draft"
	var sources struct{ Items []workpackages.Source }
	f.call(t, "GET", prefix+"/package-sources", nil, "", 200, "WorkPackageSources", &sources)
	if len(sources.Items) != 1 || sources.Items[0].ProviderID != cdPackageProvider {
		t.Fatalf("draft sources: %+v", sources.Items)
	}
	f.call(t, "GET", prefix+"/package-directories?providerInstanceId="+cdPackageProvider+"&rootId=music&path=.", nil, "", 200, "WorkPackageDirectories", nil)
	f.call(t, "GET", prefix+"/package-directories?providerInstanceId="+packageProvider+"&rootId=music&path=.", nil, "", 404, "Error", nil)
	input := workpackages.Selection{ProviderID: cdPackageProvider, RootID: "music", Path: "RJ123456", Kind: "cd_dump"}
	wrong := input
	wrong.ProviderID = packageProvider
	f.call(t, "POST", prefix+"/inspect", wrong, "", 404, "Error", nil)
	wrong = input
	wrong.Path = "../outside"
	f.call(t, "POST", prefix+"/inspect", wrong, "", 400, "Error", nil)
	f.call(t, "POST", "/works/"+f.workID+"/package-previews", input, "", 404, "Error", nil)

	work, err := f.store.CreateWork(t.Context(), "admin", works.CreateRequest{ContentType: "cd_album", Title: "CD"}, "draft-test-cd-work")
	if err != nil {
		t.Fatal(err)
	}
	wrong = input
	wrong.ProviderID = packageProvider
	f.call(t, "POST", "/works/"+work.ID+"/package-previews", wrong, "", 404, "Error", nil)
	f.call(t, "GET", "/works/"+work.ID+"/package-directories?providerInstanceId="+packageProvider+"&rootId=music&path=.", nil, "", 404, "Error", nil)

	var draft workpackages.CDAlbumDraft
	f.call(t, "POST", prefix+"/inspect", input, "", 200, "CDAlbumDraft", &draft)
	if draft.Title != "RJ123456" || draft.DiscTOC != "" || len(draft.Credits) != 0 {
		t.Fatalf("directory fallback: %+v", draft)
	}
	cover, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(draft.CoverImage, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(cover)); err != nil || cfg.Width != 2 || cfg.Height != 2 {
		t.Fatalf("invalid cover: %+v, %v", cfg, err)
	}
	dir := filepath.Join(f.root, "RJ123456")
	cue := "PERFORMER \"乐团\"\nTITLE \"夜曲\"\nFILE \"disc.wav\" WAVE\n TRACK 01 AUDIO\n TITLE \"序曲\"\n INDEX 01 00:00:00\n TRACK 02 AUDIO\n TITLE \"终曲\"\n INDEX 01 00:01:00\n"
	if err := os.WriteFile(filepath.Join(dir, "album.cue"), []byte(cue), 0600); err != nil {
		t.Fatal(err)
	}
	log := "Exact Audio Copy\r\nTOC of the extracted CD\r\nTrack | Start | Length | Start sector | End sector\r\n 1 | 0:00.00 | 0:01.00 | 0 | 74\r\n 2 | 0:01.00 | 0:02.00 | 75 | 224\r\n"
	encoded := bytes.NewBuffer([]byte{0xff, 0xfe})
	if err := binary.Write(encoded, binary.LittleEndian, utf16.Encode([]rune(log))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rip.log"), encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	draft = workpackages.CDAlbumDraft{}
	f.call(t, "POST", prefix+"/inspect", input, "", 200, "CDAlbumDraft", &draft)
	if draft.Title != "夜曲" || draft.Description != "01. 序曲\n02. 终曲" || draft.DiscTOC != "0:75:225" ||
		len(draft.Credits) != 1 || draft.Credits[0] != (works.Credit{Role: "artist", Name: "乐团"}) {
		t.Fatalf("CUE and log draft: title=%q contents=%q TOC=%q credits=%v", draft.Title, draft.Description, draft.DiscTOC, draft.Credits)
	}
	if len(draft.Discs) != 1 || len(draft.Discs[0].Tracks) != 2 {
		t.Fatal("missing audio should retain both entries in the track list")
	}
	for _, track := range draft.Discs[0].Tracks {
		if track.Source != "" || track.Cue != nil {
			t.Fatal("a missing CUE file created a playable binding")
		}
	}
	const source = "正篇/无BGM/02.wav"
	cue = strings.Replace(cue, "disc.wav", source, 1)
	if err := os.WriteFile(filepath.Join(dir, "album.cue"), []byte(cue), 0600); err != nil {
		t.Fatal(err)
	}
	draft = workpackages.CDAlbumDraft{}
	f.call(t, "POST", prefix+"/inspect", input, "", 200, "CDAlbumDraft", &draft)
	if len(draft.Discs) != 1 || len(draft.Discs[0].Tracks) != 2 {
		t.Fatal("one audio file must retain both CUE segments")
	}
	a, b := draft.Discs[0].Tracks[0], draft.Discs[0].Tracks[1]
	if a.Source != source || b.Source != source || a.Cue == nil || b.Cue == nil || a.Cue.StartFrames != 0 ||
		a.Cue.EndFrames == nil || *a.Cue.EndFrames != 75 || b.Cue.StartFrames != 75 || b.Cue.EndFrames != nil {
		t.Fatal("unexpected CUE source or frame boundaries in the draft")
	}
	var preview workpackages.Preview
	f.call(t, "POST", "/works/"+work.ID+"/package-previews", input, "", 200, "WorkPackagePreview", &preview)
	if preview.Counts.Audio != 2 || preview.Counts.Attachments != 4 {
		t.Fatalf("disc preview misclassified a CUE or EAC log: %+v", preview.Counts)
	}
	f.call(t, "POST", "/works/"+work.ID+"/packages", map[string]string{"previewId": preview.ID}, "cd-draft-import", 200, "WorkPackage", nil)
	if err := os.WriteFile(filepath.Join(dir, "disc2.cue"), []byte(cue), 0600); err != nil {
		t.Fatal(err)
	}
	draft = workpackages.CDAlbumDraft{}
	f.call(t, "POST", prefix+"/inspect", input, "", 200, "CDAlbumDraft", &draft)
	if draft.DiscTOC != "" || !strings.Contains(draft.Description, "disc2") {
		t.Fatalf("ambiguous disc layout: %+v", draft)
	}
	originalCount, err := f.store.Works(t.Context(), "admin", works.Query{ContentType: "cd_album", Limit: 10})
	if err != nil || len(originalCount) != 1 || originalCount[0].ID != work.ID {
		t.Fatal("draft published an unexpected work", err)
	}
	f.cookie = &http.Cookie{Name: f.cookie.Name, Value: "unused"}
	f.call(t, "GET", prefix+"/package-sources", nil, "", 401, "Error", nil)
}

func TestCDAlbumDraftUsesSortedFilenamesAndFirstEmbeddedCover(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	dir := filepath.Join(f.root, "Soundtrack")
	if err := os.MkdirAll(filepath.Join(dir, "Disc"), 0700); err != nil {
		t.Fatal(err)
	}
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "10. Composer-Finale.wav"), wave, 0600); err != nil {
		t.Fatal(err)
	}
	first := testkit.ScraperFLAC(testkit.ScraperBlock{Kind: 6, Body: testkit.ScraperFLACPicture(testkit.ScraperPNG(), "image/png")})
	if err = os.WriteFile(filepath.Join(dir, "Disc", "2. Composer-Opening.flac"), first, 0600); err != nil {
		t.Fatal(err)
	}
	input := workpackages.Selection{ProviderID: cdPackageProvider, RootID: "music", Path: "Soundtrack", Kind: "cd_dump"}
	var draft workpackages.CDAlbumDraft
	f.call(t, "POST", "/cd-album-draft/inspect", input, "", 200, "CDAlbumDraft", &draft)
	if draft.Title != "Soundtrack" || draft.Description != "2. Composer - Opening\n10. Composer - Finale" || !strings.HasPrefix(draft.CoverImage, "data:image/jpeg;base64,") || len(draft.Credits) != 1 || draft.Credits[0] != (works.Credit{Role: "composer", Name: "Composer"}) {
		t.Fatalf("unexpected file metadata: %+v", draft)
	}
	work, err := f.store.CreateWork(t.Context(), "admin", works.CreateRequest{ContentType: "cd_album", Title: "Soundtrack"}, "filename-draft-work")
	if err != nil {
		t.Fatal(err)
	}
	var preview workpackages.Preview
	f.call(t, "POST", "/works/"+work.ID+"/package-previews", input, "", 200, "WorkPackagePreview", &preview)
	var pkg workpackages.Package
	f.call(t, "POST", "/works/"+work.ID+"/packages", map[string]string{"previewId": preview.ID}, "filename-draft-import", 200, "WorkPackage", &pkg)
	titles := map[string]bool{}
	for _, node := range pkg.Nodes {
		if node.Kind != "audio" {
			continue
		}
		if node.Track == nil || node.Track.Title == nil || len(node.Track.Composers) != 1 || node.Track.Composers[0] != "Composer" {
			t.Fatalf("missing imported metadata: %+v", node.Track)
		}
		titles[*node.Track.Title] = true
	}
	if !titles["Opening"] || !titles["Finale"] {
		t.Fatalf("imported titles: %v", titles)
	}
}

func TestCDDiscVersionsAndCoverPriority(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	root := filepath.Join(f.root, "Three discs")
	put := func(name string, data []byte) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	first := testkit.ScraperFLAC(testkit.ScraperBlock{Kind: 6, Body: testkit.ScraperFLACPicture(testkit.ScraperPNG(), "image/png")})
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	put("FLAC/Album DISC1/01. Composer-Opening.flac", first)
	put("WAV/CD 01/01. Composer-Opening.wav", wave)
	put("Disk 2/01. Composer-Return.wav", wave)
	put("CD3/one.wav", wave)
	put("CD3/one.cue", []byte("TITLE \"Single disc title\"\nFILE \"one.wav\" WAVE\n TRACK 01 AUDIO\n TITLE \"Finale\"\n INDEX 01 00:00:00\n"))
	colored := func(w int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, 1))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	put("art/COVER.JPG", colored(3))
	put("album.webp", colored(4))
	put("cover.bin", colored(5))
	put("disk02-front.JPG", colored(6))
	input := workpackages.Selection{ProviderID: cdPackageProvider, RootID: "music", Path: "Three discs", Kind: "cd_dump"}
	expect := func(width int) {
		t.Helper()
		var draft workpackages.CDAlbumDraft
		f.call(t, "POST", "/cd-album-draft/inspect", input, "", 200, "CDAlbumDraft", &draft)
		if draft.Title != "Three discs" || draft.Description != "Disc 1\n01. Composer - Opening\n\nDisc 2\n01. Composer - Return\n\nDisc 3\n01. Finale" || draft.DiscTOC != "" {
			t.Fatalf("disc metadata: %+v", draft)
		}
		if len(draft.Discs) != 3 || len(draft.Discs[1].Tracks) != 1 || draft.Discs[1].Tracks[0].Title != "Return" || draft.Discs[1].CoverImage == "" {
			t.Fatalf("missing disc metadata: %+v", draft.Discs)
		}
		image2, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(draft.Discs[1].CoverImage, "data:image/jpeg;base64,"))
		cfg2, err := jpeg.DecodeConfig(bytes.NewReader(image2))
		if err != nil || cfg2.Width != 6 {
			t.Fatalf("wrong second disc cover: %v", err)
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(draft.CoverImage, "data:image/jpeg;base64,"))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != width {
			t.Fatalf("cover width %d, want %d: %v", cfg.Width, width, err)
		}
	}
	expect(3)
	put("art/COVER.JPG", []byte("damaged image"))
	expect(4)
	put("album.webp", []byte("damaged image"))
	expect(2)
	var draft workpackages.CDAlbumDraft
	f.call(t, "POST", "/cd-album-draft/inspect", input, "", 200, "CDAlbumDraft", &draft)
	draft.Discs[1].Tracks[0].Title = "Edited title"
	draft.Discs[1].Tracks[0].Number = 7
	draft.Discs[1].Tracks[0].Composer = "Edited composer"
	draft.Discs[0].Tracks = []works.DiscTrack{}
	var work works.Work
	f.call(t, "POST", "/works", map[string]any{"contentType": "cd_album", "title": "Three discs", "description": "", "externalIds": []any{}, "credits": []any{}, "tags": []any{}, "discs": draft.Discs}, "saved-multidisc-album", 201, "Work", &work)
	var saved works.Work
	f.call(t, "GET", "/works/"+work.ID, nil, "", 200, "Work", &saved)
	if len(saved.Discs) != 3 || saved.Discs[1].Tracks[0] != draft.Discs[1].Tracks[0] || saved.Discs[1].CoverImage != draft.Discs[1].CoverImage || len(saved.Discs[0].Tracks) != 0 {
		t.Fatal("Edited disc list did not round-trip")
	}

	var preview workpackages.Preview
	f.call(t, "POST", "/works/"+work.ID+"/package-previews", input, "", 200, "WorkPackagePreview", &preview)
	var imported workpackages.Package
	f.call(t, "POST", "/works/"+work.ID+"/packages", map[string]string{"previewId": preview.ID}, "edited-disc-import", 200, "WorkPackage", &imported)
	checkTrack := func(pkg workpackages.Package, title string) string {
		t.Helper()
		for _, node := range pkg.Nodes {
			if node.Path != "Disk 2/01. Composer-Return.wav" {
				continue
			}
			if node.SourceTrackID == "" || node.Track == nil || node.Track.Title == nil || *node.Track.Title != title ||
				len(node.Track.Composers) != 1 || node.Track.Composers[0] != "Edited composer" {
				t.Fatal("missing confirmed disc title, composer or playable source")
			}
			return node.SourceTrackID
		}
		t.Fatal("second disc missing from imported package")
		return ""
	}
	source := checkTrack(imported, "Edited title")
	// 编辑曲目资料后无需重导入即可在当前副本中展示，播放仍指向原来源。
	saved.Discs[1].Tracks[0].Title = "Renamed after import"
	edit := works.UpdateRequest{ExpectedRevision: saved.Revision, Title: saved.Title, Description: saved.Description,
		ExternalIDs: saved.ExternalIDs, Credits: saved.Credits, Tags: saved.Tags, Discs: saved.Discs}
	f.call(t, "PUT", "/works/"+work.ID, edit, "disc-update-after-import", 200, "Work", nil)
	var packages struct {
		Items []workpackages.Package `json:"items"`
	}
	f.call(t, "GET", "/works/"+work.ID+"/packages", nil, "", 200, "WorkPackages", &packages)
	if len(packages.Items) != 1 || packages.Items[0].ID != imported.ID || checkTrack(packages.Items[0], "Renamed after import") != source {
		t.Fatal("editing disc metadata changed the package or source identity")
	}
}
