package online

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
)

type gd3Plugin struct {
	client *http.Client
	auth   gd3Auth
}

// GD3 使用获得独立应用授权的 Web Service 账号。
func GD3(client *http.Client, username, password string) scraper.Plugin {
	if client == nil {
		client = http.DefaultClient
	}
	// SOAP 凭据随请求正文发送，任何重定向都必须在重发正文前停止。
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return gd3Plugin{client: &c, auth: gd3Auth{Username: strings.TrimSpace(username), Password: password}}
}

func (p gd3Plugin) Descriptor() scraper.Descriptor {
	return scraper.Descriptor{PluginID: "musicfs.scraper.gd3", Name: "GD3", Type: "scraper",
		Fields: []string{"albumDetails"}, ExternalIDNamespace: "gd3", RequiresDiscTOC: true,
		Available: p.auth.Username != "" && p.auth.Password != ""}
}

func (p gd3Plugin) Search(ctx context.Context, field string, q scraper.Query) ([]scraper.Item, error) {
	if field != "albumDetails" {
		return nil, fault.Fail("UNSUPPORTED", "Unsupported GD3 field")
	}
	if !p.Descriptor().Available {
		return nil, fault.Fail("SOURCE_UNAVAILABLE", "GD3 Web Service credentials are missing")
	}
	toc, err := scraper.ParseDiscTOC(q.DiscTOC)
	if err != nil {
		return nil, err
	}
	selection := strings.TrimSpace(q.ExternalID)
	if selection != "" {
		code, err := strconv.ParseInt(selection, 10, 32)
		if err != nil || code <= 0 {
			return nil, fault.Fail("INVALID_ARGUMENT", "Invalid GD3 album code")
		}
		selection = strconv.FormatInt(code, 10)
	}
	// GD3 需要以绝对扇区表示各轨起点与导出区起点，包括 150 扇区的引入偏移。
	offsets := make([]string, 0, len(toc.Tracks)+1)
	for _, track := range toc.Tracks {
		offsets = append(offsets, strconv.Itoa(track.Start+150))
	}
	offsets = append(offsets, strconv.Itoa(toc.LeadOut+150))
	match := gd3MatchRequest{CDID: strings.Join(offsets, " ")}
	response, err := p.call(ctx, gd3Body{Match: &match}, p.auth)
	if err != nil {
		return nil, err
	}
	if response.Match == nil {
		return nil, gd3InvalidResponse()
	}
	var candidates []scraper.Item
	exact := make(map[int]gd3Match)
	seen := make(map[int]bool)
	var selected *gd3Match
	for _, row := range response.Match.Albums {
		if row.AlbumCode <= 0 || row.MatchType < 1 || row.MatchType > 6 {
			continue
		}
		id := strconv.Itoa(row.AlbumCode)
		if selection == id {
			selected = &row
			break
		}
		if row.MatchType == 1 || row.MatchType == 3 {
			exact[row.AlbumCode] = row
		}
		if !seen[row.AlbumCode] && strings.TrimSpace(row.Album) != "" {
			seen[row.AlbumCode] = true
			candidates = append(candidates, scraper.Item{ID: id, Title: row.Album, Album: row.Album, Artist: row.Artist})
		}
	}
	// 详情可能消耗查询配额。多项精确匹配和近似匹配只返回摘要，待用户指定编号。
	if selection == "" && len(exact) == 1 {
		for _, row := range exact {
			selected = &row
		}
	}
	if selected == nil {
		if selection != "" {
			return []scraper.Item{}, nil
		}
		return candidates, nil
	}
	auth := p.auth
	auth.RequestID = selected.RequestID
	if auth.RequestID == 0 {
		auth.RequestID = response.Auth.RequestID
	}
	details, err := p.call(ctx, gd3Body{Retrieve: &gd3AlbumRequest{AlbumID: selected.AlbumCode}}, auth)
	if err != nil {
		return nil, err
	}
	if details.Retrieve == nil || details.Retrieve.Album == nil {
		return nil, gd3InvalidResponse()
	}
	album := details.Retrieve.Album
	if strings.TrimSpace(album.Album) == "" || (album.AlbumCode != selected.AlbumCode && album.AlbumID != selected.AlbumCode) {
		return nil, gd3InvalidResponse()
	}
	item := scraper.Item{ID: strconv.Itoa(selected.AlbumCode), Title: album.Album, Album: album.Album,
		Artist: album.Artist, Date: album.AlbumYear, Genre: album.Genre, Publisher: album.Publisher}
	for _, track := range album.Tracks {
		if strings.TrimSpace(track.TrackName) != "" {
			item.Tracks = append(item.Tracks, scraper.Track{Title: track.TrackName, Artist: track.TrackArtist, Composer: track.ComposerName,
				Number: track.TrackNumber, Duration: float64(track.TrackLength) / 1000})
		}
	}
	return []scraper.Item{item}, nil
}
