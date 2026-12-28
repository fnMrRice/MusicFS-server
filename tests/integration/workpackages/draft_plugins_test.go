package workpackages_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestCDDraftUsesCodecCandidatesAndOptionalArtwork(t *testing.T) {
	root := t.TempDir()
	webm := []byte("\x1a\x45\xdf\xa3\x87\x42\x82\x84webm")
	wave, err := os.ReadFile(filepath.Join(testkit.RepositoryRoot(), "tests/testdata/audio/markers.wav"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"01. Opening.WeBm": webm,
		"02. Finale.wave":  wave,
		"03. Invalid.webm": []byte("unrecognized"),
		"04. Copy.backup":  wave,
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	extract := func(ctx context.Context, file io.ReaderAt, size int64) []byte {
		calls++
		header := make([]byte, len(webm))
		_, err := file.ReadAt(header, 0)
		if ctx.Err() != nil || size != int64(len(webm)) || err != nil || !bytes.Equal(header, webm) {
			t.Fatal("unexpected artwork input")
		}
		return testkit.ScraperPNG()
	}
	for _, tc := range []struct {
		name    string
		extract workpackages.EmbeddedArtwork
	}{
		{"without artwork provider", nil},
		{"injected artwork provider", extract},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, packages := cdServices(t, root, tc.extract)
			input := workpackages.Selection{ProviderID: cdProvider, RootID: "music", Path: ".", Kind: "cd_dump"}
			draft, err := packages.InspectCDAlbum(t.Context(), "admin", input)
			if err != nil {
				t.Fatal(err)
			}
			if len(draft.Discs) != 1 || len(draft.Discs[0].Tracks) != 2 ||
				draft.Discs[0].Tracks[0].Source != "01. Opening.WeBm" || draft.Discs[0].Tracks[1].Source != "02. Finale.wave" {
				t.Fatalf("unexpected tracks: %+v", draft.Discs)
			}
			if (draft.CoverImage != "") != (tc.extract != nil) {
				t.Fatal("draft ignored the selected artwork provider")
			}
		})
	}
	if calls != 1 {
		t.Fatalf("unexpected embedded artwork reads: %d", calls)
	}
}
