package scraperonline_test

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/scraper/online"
	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
)

func TestCTDBLooksUpDiscLayoutAndMapsRelease(t *testing.T) {
	const toc = "-0:15000:29208:40000"
	const cover = "https://coverartarchive.org/release/test/front.jpg"
	client := catalogClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Method != "GET" || r.URL.Scheme != "https" || r.Host != "db.cue.tools" || r.URL.Path != "/lookup2.php" ||
			query.Get("version") != "3" || query.Get("toc") != toc || query.Get("ctdb") != "0" || query.Get("metadata") != "default" {
			t.Fatalf("incorrect CTDB lookup: %s", r.URL)
		}
		fmt.Fprint(w, `<ctdb xmlns="http://db.cuetools.net/ns/mmd-1.0#"><metadata source="musicbrainz" id="`+releaseID+`" album="Album" artist="Artist" year="1990" discnumber="2">
			<track name="First"/><track name="Second" artist="Solo"/>
			<label name="Label"/><release date="1991-06"/>
			<coverart primary="1" uri="https://untrusted.invalid/cover.jpg"/>
			<coverart primary="0" uri="https://coverartarchive.org/back.jpg"/>
			<coverart primary="1" uri="http://coverartarchive.org/release/test/front.jpg"/>
			</metadata></ctdb>`)
	})
	p := online.CTDB(client)
	if !p.Descriptor().RequiresDiscTOC {
		t.Fatal("CTDB did not declare its required disc layout")
	}
	for _, field := range []string{"albumDetails", "albumTracks", "artwork"} {
		items, err := p.Search(t.Context(), field, scraper.Query{DiscTOC: toc})
		if err != nil || len(items) != 1 {
			t.Fatalf("%s lookup: %+v, %v", field, items, err)
		}
		item := items[0]
		if item.ID != "musicbrainz:"+releaseID || item.Title != "Album" || item.ImageURL != cover || item.Publisher != "Label" || item.Date != "1991-06" {
			t.Fatalf("unexpected release: %+v", item)
		}
		if field == "albumTracks" && (len(item.Tracks) != 2 || item.Tracks[0].Artist != "Artist" || item.Tracks[1].Disc != 2 || item.Tracks[1].Number != 2 || item.Tracks[1].Artist != "Solo") {
			t.Fatalf("unexpected disc tracks: %+v", item.Tracks)
		}
	}
}

func TestCTDBRequiresOrderedOffsetsAndAudio(t *testing.T) {
	p := online.CTDB(catalogClient(t, func(http.ResponseWriter, *http.Request) { t.Fatal("invalid layout reached CTDB") }))
	for _, toc := range []string{"", "0", "0:0", "0:15:2", "0:-15", "-0:3", "0:-30:40:80", "0:1e4", "0:+3", strings.Repeat("0:", 100) + "120"} {
		if _, err := p.Search(t.Context(), "albumDetails", scraper.Query{Title: "Name", DiscTOC: toc}); err == nil {
			t.Errorf("invalid layout accepted: %s", toc)
		}
	}
}

func TestCTDBPublicDiscMetadata(t *testing.T) {
	if os.Getenv("MUSICFS_ONLINE_LIVE") != "1" {
		t.Skip("explicit public-network validation not enabled")
	}
	p := online.CTDB(&http.Client{Timeout: 20 * time.Second})
	items, err := p.Search(t.Context(), "albumTracks", scraper.Query{DiscTOC: "0:26757:46377:78154:102883:122175:152851:180775:209211:237011:260499:299072"})
	if err != nil {
		t.Fatal(err)
	}
	for _, album := range items {
		if album.Title == "The Division Bell" && len(album.Tracks) == 11 && scraper.AllowsImageURL(album.ImageURL, p.Descriptor().ImageHosts) {
			return
		}
	}
	t.Fatalf("CTDB returned %d editions without the expected tracks and artwork", len(items))
}
