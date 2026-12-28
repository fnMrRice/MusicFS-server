package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestWorkDiscCueSegmentsRoundTrip(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	discs := []works.AlbumDisc{{Number: 1, Tracks: []works.DiscTrack{
		{Number: 2, Title: "Intro", Source: "CD1/image.flac", Cue: &cuesheet.Segment{StartFrames: 0, EndFrames: new(int64(76))}},
		{Number: 5, Title: "Main", Source: "CD1/image.flac", Cue: &cuesheet.Segment{StartFrames: 76}},
	}}}
	input := map[string]any{
		"contentType": "cd_album", "title": "Concert", "description": "",
		"externalIds": []any{}, "credits": []any{}, "tags": []string{}, "discs": discs,
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	testkit.ValidateHTTP(t, "CreateWork", raw)
	var created works.Work
	f.call(t, "POST", "/works", input, "cue-segment-create", 201, "Work", &created)
	if !reflect.DeepEqual(created.Discs, discs) {
		t.Fatalf("segment creation lost file or range: %+v", created.Discs)
	}
	path := "/works/" + created.ID
	delete(input, "contentType")
	input["expectedRevision"] = created.Revision
	discs[0].Tracks[0].Cue.EndFrames = new(int64(77))
	f.call(t, "PUT", path, input, "cue-overlap-edit", 400, "Error", nil)
	discs[0].Tracks[1].Cue.StartFrames = 77
	var saved works.Work
	f.call(t, "PUT", path, input, "cue-segment-edit", 200, "Work", &saved)
	var detail works.Work
	f.call(t, "GET", path, nil, "", 200, "Work", &detail)
	if !reflect.DeepEqual(saved.Discs, discs) || !reflect.DeepEqual(detail.Discs, discs) || detail.Revision != 2 {
		t.Fatal("CUE boundaries or revision changed on readback")
	}
	f.call(t, "PUT", path, input, "cue-segment-edit", 200, "Work", nil)
	discs[0].Tracks[0].Cue.StartFrames = 1
	f.call(t, "PUT", path, input, "cue-segment-edit", 409, "Error", nil)
}

// 两张碟使用相同曲号。覆盖单碟升级为多碟、列表裁剪、基础资料保存和显式清空。
func TestWorkDiscEditPreserveClearAndReplay(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	input := map[string]any{
		"contentType": "cd_album", "title": "Concert", "description": "Live",
		"externalIds": []any{}, "credits": []any{}, "tags": []string{}, "discToc": "0:12000:25000",
		"discs": []works.AlbumDisc{{Number: 0, Tracks: []works.DiscTrack{{Number: 1, Title: "Opening"}}}},
	}
	var created works.Work
	f.call(t, "POST", "/works", input, "disc-single-create", 201, "Work", &created)
	if created.DiscTOC != input["discToc"] || len(created.Discs) != 1 || created.Discs[0].Number != 0 {
		t.Fatal("unnumbered disc or TOC missing")
	}
	// 未压缩的封面使 PUT 超过普通控制请求的 64 KiB 限制。
	var artwork bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&artwork, image.NewGray(image.Rect(0, 0, 300, 300))); err != nil {
		t.Fatal(err)
	}
	discs := []works.AlbumDisc{
		{Number: 1, Tracks: []works.DiscTrack{{Number: 1, Title: "Opening", Source: "Disc 1/01.wav"}}},
		{Number: 2, CoverImage: "data:image/png;base64," + base64.StdEncoding.EncodeToString(artwork.Bytes()),
			Tracks: []works.DiscTrack{{Number: 1, Title: "Finale", Composer: "Author", Source: "Disc 2/01.wav"}}},
	}
	input["discs"] = discs
	f.call(t, "POST", "/works", input, "disc-ambiguous-toc", 400, "Error", nil)
	delete(input, "contentType")
	delete(input, "discToc")
	input["expectedRevision"] = created.Revision
	path := "/works/" + created.ID
	raw, err := json.Marshal(input)
	if err != nil || len(raw) <= 64<<10 {
		t.Fatal("expected a large disc update", err)
	}
	testkit.ValidateHTTP(t, "UpdateWork", raw)
	var updated works.Work
	f.call(t, "PUT", path, input, "disc-multi-update", 200, "Work", &updated)
	if updated.DiscTOC != "" || !reflect.DeepEqual(updated.Discs, discs) {
		t.Fatal("unexpected TOC, cover or track binding after multi-disc update")
	}
	list := f.call(t, "GET", "/works?contentType=cd_album", nil, "", 200, "Works", nil).Body.String()
	if !strings.Contains(list, created.ID) || strings.Contains(list, `"discs"`) || strings.Contains(list, "base64") {
		t.Fatal("work list must contain the album summary without disc payloads")
	}

	delete(input, "discs")
	input["expectedRevision"] = updated.Revision
	input["title"] = "Renamed"
	var kept works.Work
	f.call(t, "PUT", path, input, "disc-preserve", 200, "Work", &kept)
	if !reflect.DeepEqual(kept.Discs, discs) || kept.Title != "Renamed" {
		t.Fatal("omitting discs lost album details")
	}
	input["discs"] = []any{}
	f.call(t, "PUT", path, input, "disc-preserve", 409, "Error", nil)
	input["expectedRevision"] = kept.Revision
	first := f.call(t, "PUT", path, input, "disc-clear", 200, "Work", nil)
	replay := f.call(t, "PUT", path, input, "disc-clear", 200, "Work", nil)
	detail := f.call(t, "GET", path, nil, "", 200, "Work", nil)
	if !bytes.Equal(first.Body.Bytes(), replay.Body.Bytes()) ||
		strings.Contains(first.Body.String(), `"discs"`) || strings.Contains(detail.Body.String(), `"discs"`) {
		t.Fatal("explicit clearing or idempotent replay failed")
	}
	delete(input, "discs")
	f.call(t, "PUT", path, input, "disc-clear", 409, "Error", nil)
}

func TestWorkDiscHTTPRejectsMalformedMetadata(t *testing.T) {
	f := &packageCatalogFixture{packageHTTPFixture: newPackageHTTP(t)}
	input := map[string]any{
		"contentType": "cd_album", "title": "Concert", "description": "",
		"externalIds": []any{}, "credits": []any{}, "tags": []string{},
	}
	for name, value := range map[string]string{
		"null":             `null`,
		"missing-number":   `[{"tracks":[]}]`,
		"null-number":      `[{"number":null,"tracks":[]}]`,
		"missing-tracks":   `[{"number":1}]`,
		"duplicate-disc":   `[{"number":1,"tracks":[]},{"number":1,"tracks":[]}]`,
		"duplicate-track":  `[{"number":1,"tracks":[{"number":1,"title":"A","composer":""},{"number":1,"title":"B","composer":""}]}]`,
		"duplicate-source": `[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","source":"a.wav"}]},{"number":2,"tracks":[{"number":1,"title":"B","composer":"","source":"a.wav"}]}]`,
		"missing-composer": `[{"number":1,"tracks":[{"number":1,"title":"A"}]}]`,
		"null-source":      `[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","source":null}]}]`,
		"parent-source":    `[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","source":"../x.wav"}]}]`,
		"drive-source":     `[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","source":"D:/x.wav"}]}]`,
		"bad-art":          `[{"number":1,"tracks":[],"coverImage":"data:image/png;base64,AAF="}]`,
		"unknown-field":    `[{"number":1,"tracks":[],"unrecognized":1}]`,
		"cue-no-source":    `[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","cue":{"startFrames":1}}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			input["discs"] = json.RawMessage(value)
			f.call(t, "POST", "/works", input, "invalid-disc-"+name, 400, "Error", nil)
		})
	}
	for name, cue := range map[string]string{
		"null": `null`, "missing-start": `{}`, "null-start": `{"startFrames":null}`, "negative": `{"startFrames":-1}`,
		"null-end": `{"startFrames":0,"endFrames":null}`, "fraction": `{"startFrames":0.5}`,
		"unknown": `{"startFrames":0,"extra":1}`, "zero-length": `{"startFrames":4,"endFrames":4}`,
	} {
		t.Run("cue-"+name, func(t *testing.T) {
			input["discs"] = json.RawMessage(`[{"number":1,"tracks":[{"number":1,"title":"A","composer":"","source":"a.wav","cue":` + cue + `}]}]`)
			f.call(t, "POST", "/works", input, "invalid-cue-"+name, 400, "Error", nil)
		})
	}
	input["contentType"] = "asmr"
	input["discs"] = json.RawMessage(`[{"number":1,"tracks":[]}]`)
	f.call(t, "POST", "/works", input, "invalid-disc-type", 400, "Error", nil)
}
