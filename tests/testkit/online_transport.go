package testkit

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// OnlineTransport 在测试中模拟真实在线插件的上游 API。
type OnlineTransport struct {
	Args                []string
	accountRead         atomic.Bool
	recommendationReads atomic.Uint32
}

func (f *OnlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasPrefix(r.URL.Path, "/eapi/") && !strings.Contains(r.URL.Path, "/login/") && r.URL.Path != "/eapi/nuser/account/get" {
		var err error
		r, err = DecodeNeteaseFixture(r)
		if err != nil {
			return nil, err
		}
	}

	if len(f.Args) == 1 && f.Args[0] == "playlist-download" {
		if res := downloadFixture(r); res != nil {
			return res, nil
		}
	}
	if r.URL.Query().Get("s") == "slow" {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	status, body := 200, `{"code":200,"result":{"songs":[{"id":42,"name":"Synthetic","artists":[{"name":"Artist"}],"album":{"name":"Album"},"duration":120000}],"songCount":1,"hasMore":false}}`
	switch r.URL.Path {
	case "/eapi/login/qrcode/unikey":
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":200,"unikey":"fixture-challenge"}`))}, nil
	case "/eapi/login/qrcode/client/login":
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": []string{"MUSIC_U=fixture-account-token; Secure"}}, Body: io.NopCloser(strings.NewReader(`{"code":803}`))}, nil
	case "/eapi/nuser/account/get":
		body = `{"code":200,"profile":{"userId":12345,"vipType":11,"nickname":"Fixture listener","avatarUrl":"http://p2.music.126.net/fixture/avatar.jpg"}}`
		if len(f.Args) == 1 && !f.accountRead.Swap(true) {
			switch f.Args[0] {
			case "account-offline":
				status = http.StatusServiceUnavailable
			case "account-expired":
				status = http.StatusUnauthorized
			}
		}
	case "/api/search/get":
		switch r.URL.Query().Get("type") {
		case "10":
			body = `{"code":200,"result":{"albums":[{"id":91,"name":"Album","size":2}],"albumCount":1}}`
		case "100":
			body = `{"code":200,"result":{"artists":[{"id":92,"name":"Artist","albumSize":1,"musicSize":2}],"artistCount":1}}`
		case "1000":
			body = `{"code":200,"result":{"playlists":[{"id":91,"name":"Playlist","trackCount":3}],"playlistCount":1}}`
		}
	case "/api/v1/album/91":
		body = `{"code":200,"album":{"id":91,"name":"Album","size":1},"songs":[{"id":42,"name":"Track","ar":[],"al":{},"dt":123}]}`
	case "/api/artist/92":
		body = `{"code":200,"artist":{"id":92,"name":"Artist","albumSize":1,"musicSize":2}}`
	case "/api/artist/albums/92":
		body = `{"code":200,"artist":{"id":92,"name":"Artist"},"hotAlbums":[{"id":91,"name":"Album","size":1}],"more":false}`
	case "/api/v1/artist/songs":
		body = `{"code":200,"songs":[{"id":42,"name":"Track","artists":[],"album":{},"duration":123}],"more":false,"total":1}`
	case "/api/v3/song/detail":
		body = `{"code":200,"songs":[{"id":42,"name":"Synthetic","ar":[],"al":{"name":"Album"},"dt":120000}]}`
		if len(f.Args) == 1 && f.Args[0] == "catalog-match" {
			body = catalogMatchSongs(r.URL.Query().Get("c"))
		}
	case "/api/v2/resource/comments":
		body = `{"code":200,"data":{"totalCount":1,"hasMore":false,"comments":[{"commentId":99,"content":"Test","time":1735000000000,"user":{"nickname":"First","avatarUrl":"http://p1.music.126.net/a.png"}}]}}`
	case "/api/resource/comments/add", "/api/resource/comments/reply":
		body = `{"code":200,"comment":{"commentId":100,"threadId":"R_SO_4_42"}}`
	case "/api/song/enhance/player/url/v1":
		body = `{"code":200,"data":[{"id":42,"code":200,"type":"mp3","level":"exhigh","size":128,"url":"https://m8.music.126.net/fixture.mp3"}]}`
	case "/api/personalized/playlist":
		if len(f.Args) == 2 && f.Args[0] == "recommendation-rate-limit" && f.recommendationReads.Load() == 2 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {f.Args[1]}}, Body: http.NoBody}, nil
		}
		body = `{"code":200,"result":[{"id":91,"name":"Synthetic","copywriter":"Public","trackCount":3}]}`
	case "/api/v3/discovery/recommend/songs":
		if len(f.Args) == 2 && f.Args[0] == "recommendation-rate-limit" && f.recommendationReads.Add(1) == 2 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {f.Args[1]}}, Body: http.NoBody}, nil
		}
		body = `{"code":200,"data":{"dailySongs":[{"id":42,"name":"Daily song","ar":[],"al":{"name":"Album","picUrl":"https://p2.music.126.net/daily.jpg"},"dt":120000}]}}`
	case "/api/user/playlist":
		if r.URL.Query().Get("uid") != "12345" {
			return nil, fmt.Errorf("account playlist request used an unexpected account")
		}
		body = `{"code":200,"more":false,"playlist":[{"id":91,"name":"Account playlist","trackCount":3}]}`
	case "/api/v6/playlist/detail":
		body = `{"code":200,"playlist":{"id":91,"name":"Synthetic","privacy":0,"trackCount":3,"trackIds":[{"id":42},{"id":42},{"id":43}]}}`
		if len(f.Args) == 1 && f.Args[0] == "catalog-match" {
			body = `{"code":200,"playlist":{"id":91,"name":"Favorites","userId":12345,"privacy":0,"trackCount":2,"trackIds":[{"id":42},{"id":43}]}}`
		}
	case "/soso/fcgi-bin/client_search_cp":
		status, body = 500, ""
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}
