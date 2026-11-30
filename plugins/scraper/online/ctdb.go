package online

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
)

var ctdbImageHosts = []string{"coverartarchive.org", "archive.org", "*.archive.org", "i.discogs.com", "img.discogs.com"}

// CTDB 以实际光盘布局查询 EAC 同源的发行资料，只访问只读元数据端点。
func CTDB(client *http.Client) scraper.Plugin {
	p := newLookupPlugin(client, "ctdb", "CUETools Database (CTDB)", []string{"albumDetails", "albumTracks", "artwork"}, searchCTDB, ctdbImageHosts...)
	p.descriptor.RequiresDiscTOC = true
	return p
}

type ctdbRelease struct {
	ID       string `xml:"id,attr"`
	Source   string `xml:"source,attr"`
	Album    string `xml:"album,attr"`
	Artist   string `xml:"artist,attr"`
	Year     string `xml:"year,attr"`
	Genre    string `xml:"genre,attr"`
	Disc     string `xml:"discnumber,attr"`
	InfoURL  string `xml:"infourl,attr"`
	Extra    string `xml:"extra"`
	Releases []struct {
		Date string `xml:"date,attr"`
	} `xml:"release"`
	Labels []struct {
		Name string `xml:"name,attr"`
	} `xml:"label"`
	Covers []struct {
		Primary bool   `xml:"primary,attr"`
		URI     string `xml:"uri,attr"`
		Thumb   string `xml:"uri150,attr"`
	} `xml:"coverart"`
	Tracks []struct {
		Title  string `xml:"name,attr"`
		Artist string `xml:"artist,attr"`
	} `xml:"track"`
}

func searchCTDB(ctx context.Context, client *http.Client, field string, q scraper.Query) ([]scraper.Item, error) {
	if _, err := scraper.ParseDiscTOC(q.DiscTOC); err != nil {
		return nil, err
	}
	params := url.Values{"version": {"3"}, "ctdb": {"0"}, "fuzzy": {"0"}, "metadata": {"default"}, "toc": {strings.TrimSpace(q.DiscTOC)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://db.cue.tools/lookup2.php?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/xml")
	resp, err := catalogRequest(client, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const maximum = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maximum+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maximum {
		return nil, errors.New("CTDB response is too large")
	}
	var catalog struct {
		XMLName xml.Name      `xml:"http://db.cuetools.net/ns/mmd-1.0# ctdb"`
		Albums  []ctdbRelease `xml:"metadata"`
	}
	if err := xml.Unmarshal(data, &catalog); err != nil {
		return nil, errors.New("invalid CTDB metadata response")
	}
	items := []scraper.Item{}
	for _, release := range catalog.Albums {
		if release.Source == "" || release.ID == "" || strings.TrimSpace(release.Album) == "" {
			continue
		}
		item := release.item(field)
		if field == "albumTracks" && len(item.Tracks) == 0 || field == "artwork" && item.ImageURL == "" {
			continue
		}
		items = append(items, item)
	}
	return items, nil
}

func (r ctdbRelease) item(field string) scraper.Item {
	item := scraper.Item{ID: r.Source + ":" + r.ID, Title: r.Album, Album: r.Album, Artist: r.Artist,
		Genre: r.Genre, Date: r.Year, Description: r.Extra, ImageURL: r.cover()}
	if r.Source == "musicbrainz" && brainzID.MatchString(r.ID) {
		item.SourceURL = brainzSite + "/release/" + r.ID
	} else if u, err := url.Parse(r.InfoURL); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		item.SourceURL = u.String()
	}
	for _, release := range r.Releases {
		if release.Date != "" {
			item.Date = release.Date
			break
		}
	}
	var labels []string
	for _, label := range r.Labels {
		if label.Name != "" {
			labels = append(labels, label.Name)
		}
	}
	item.Publisher = strings.Join(labels, ", ")
	if field == "albumTracks" {
		disc, _ := strconv.Atoi(r.Disc)
		for index, track := range r.Tracks {
			if strings.TrimSpace(track.Title) == "" {
				item.Tracks = nil
				break
			}
			artist := track.Artist
			if artist == "" {
				artist = r.Artist
			}
			item.Tracks = append(item.Tracks, scraper.Track{Title: track.Title, Artist: artist, Number: index + 1, Disc: max(0, disc)})
		}
	}
	return item
}

func (r ctdbRelease) cover() string {
	fallback := ""
	for _, cover := range r.Covers {
		for _, raw := range []string{cover.URI, cover.Thumb} {
			// CTDB 部分历史图片使用 HTTP 链接，已声明图片站一律使用 HTTPS。
			image := raw
			if legacy, ok := strings.CutPrefix(raw, "http://"); ok {
				image = "https://" + legacy
			}
			if !scraper.AllowsImageURL(image, ctdbImageHosts) {
				continue
			}
			if cover.Primary {
				return image
			}
			if fallback == "" {
				fallback = image
			}
			break
		}
	}
	return fallback
}
