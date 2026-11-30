package online

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
)

type gd3Transport func(*http.Request) (*http.Response, error)

func (f gd3Transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGD3MatchesTOCAndRetrievesOneAlbum(t *testing.T) {
	for _, tc := range []struct {
		name, matches, selection string
		retrieve, count          int
	}{
		{"unique exact", "10:2 11:3 11:3", "", 11, 1},
		{"ambiguous exact", "10:1 11:3", "", 0, 2},
		{"inexact", "10:4", "", 0, 1},
		{"selected match", "10:1 11:3", "10", 10, 1},
		{"foreign selection", "10:1", "21", 0, 0},
		{"miss", "0:0", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookups := 0
			client := &http.Client{Transport: gd3Transport(func(r *http.Request) (*http.Response, error) {
				w := httptest.NewRecorder()
				var req gd3Envelope
				if r.Method != "POST" || r.URL.String() != "https://gdwebservice.getdigitaldata.com/GD3.asmx" || xml.NewDecoder(r.Body).Decode(&req) != nil ||
					req.Header.Auth.Username != "demo<&" || req.Header.Auth.Password != "p&>" {
					t.Error("Invalid GD3 envelope or credentials")
				}
				fmt.Fprint(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>`)
				switch r.Header.Get("SOAPAction") {
				case `"https://gdwebservice.getdigitaldata.com/GD3/MatchCDID"`:
					if req.Body.Match == nil || req.Body.Match.CDID != "150 12495 28914" || req.Body.Retrieve != nil {
						t.Error("Invalid disc offsets or lead-out")
					}
					fmt.Fprint(w, `<MatchCDIDResponse xmlns="https://gdwebservice.getdigitaldata.com/GD3"><MatchCDIDResult>`)
					for _, match := range strings.Fields(tc.matches) {
						id, quality, _ := strings.Cut(match, ":")
						fmt.Fprintf(w, "<AlbumCode><AlbumCode>%s</AlbumCode><MatchType>%s</MatchType><Album>Concert</Album><RequestID>17</RequestID></AlbumCode>", id, quality)
					}
					fmt.Fprint(w, "</MatchCDIDResult></MatchCDIDResponse>")
				case `"https://gdwebservice.getdigitaldata.com/GD3/RetrieveAlbum"`:
					lookups++
					if req.Body.Retrieve == nil || req.Body.Retrieve.AlbumID != tc.retrieve || req.Header.Auth.RequestID != 17 {
						t.Error("Unexpected album detail lookup")
					}
					fmt.Fprintf(w, `<RetrieveAlbumResponse xmlns="https://gdwebservice.getdigitaldata.com/GD3"><RetrieveAlbumResult><AlbumCode>%d</AlbumCode><Album>Concert</Album><Artist>Solo</Artist><AlbumYear>2012</AlbumYear><Publisher>Label</Publisher><Genre>Live</Genre><trackMeta><TrackMeta><TrackName>Overture</TrackName><TrackArtist>Band</TrackArtist><TrackNumber>1</TrackNumber><TrackLength>53750</TrackLength><ComposerName>Author</ComposerName></TrackMeta></trackMeta></RetrieveAlbumResult></RetrieveAlbumResponse>`, tc.retrieve)
				default:
					t.Error("Unexpected SOAP action")
				}
				fmt.Fprint(w, "</soap:Body></soap:Envelope>")
				return w.Result(), nil
			})}
			items, err := GD3(client, "demo<&", "p&>").Search(t.Context(), "albumDetails", scraper.Query{DiscTOC: "0:12345:28764", ExternalID: tc.selection})
			if err != nil || len(items) != tc.count {
				t.Fatalf("Unexpected candidates: %+v %v", items, err)
			}
			if tc.retrieve == 0 {
				if lookups != 0 {
					t.Fatal("Retrieved album details without an unambiguous match")
				}
				return
			}
			item := items[0]
			if lookups != 1 || item.ID != strconv.Itoa(tc.retrieve) || item.Publisher != "Label" || item.Date != "2012" || len(item.Tracks) != 1 ||
				item.Tracks[0].Title != "Overture" || item.Tracks[0].Duration != 53.75 || item.Tracks[0].Composer != "Author" {
				t.Fatalf("Unexpected GD3 details: %+v", item)
			}
		})
	}
}

func TestGD3CredentialsAndInvalidTOCDoNotSendRequests(t *testing.T) {
	client := &http.Client{Transport: gd3Transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("Unexpected GD3 request")
		return nil, nil
	})}
	for _, username := range []string{"", "licensed"} {
		plugin := GD3(client, username, "pass")
		if plugin.Descriptor().Available != (username != "") || !plugin.Descriptor().RequiresDiscTOC {
			t.Fatal("Invalid GD3 availability")
		}
		if _, err := plugin.Search(t.Context(), "albumDetails", scraper.Query{}); err == nil {
			t.Fatal("Accepted missing TOC or credentials")
		}
	}
}
