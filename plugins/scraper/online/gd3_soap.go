package online

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"

	"github.com/fnMrRice/MusicFS-server/sdk/fault"
)

// 官方契约见 https://gdwebservice.getdigitaldata.com/GD3.asmx?WSDL 。
const gd3Namespace = "https://gdwebservice.getdigitaldata.com/GD3"

type gd3Auth struct {
	Username  string
	Password  string
	RequestID int
}

type gd3MatchRequest struct{ CDID string }
type gd3AlbumRequest struct{ AlbumID, LanguageCode int }

type gd3Body struct {
	Match    *gd3MatchRequest `xml:"https://gdwebservice.getdigitaldata.com/GD3 MatchCDID,omitempty"`
	Retrieve *gd3AlbumRequest `xml:"https://gdwebservice.getdigitaldata.com/GD3 RetrieveAlbum,omitempty"`
}

type gd3Envelope struct {
	XMLName xml.Name `xml:"http://schemas.xmlsoap.org/soap/envelope/ Envelope"`
	Header  struct {
		Auth gd3Auth `xml:"https://gdwebservice.getdigitaldata.com/GD3 AuthHeader"`
	}
	Body gd3Body
}

type gd3Match struct {
	AlbumCode, MatchType, RequestID int
	Album, Artist                   string
}

type gd3Album struct {
	AlbumID, AlbumCode                         int
	Album, Artist, AlbumYear, Genre, Publisher string
	Tracks                                     []struct {
		TrackName, TrackArtist, ComposerName string
		TrackNumber, TrackLength             int
	} `xml:"trackMeta>TrackMeta"`
}

type gd3Response struct {
	XMLName xml.Name `xml:"http://schemas.xmlsoap.org/soap/envelope/ Envelope"`
	Auth    gd3Auth  `xml:"Header>AuthHeader"`
	Match   *struct {
		Albums []gd3Match `xml:"MatchCDIDResult>AlbumCode"`
	} `xml:"Body>MatchCDIDResponse"`
	Retrieve *struct {
		Album *gd3Album `xml:"RetrieveAlbumResult"`
	} `xml:"Body>RetrieveAlbumResponse"`
}

func gd3InvalidResponse() error {
	return fault.Fail("SOURCE_UNAVAILABLE", "Invalid GD3 service response")
}

func (p gd3Plugin) call(ctx context.Context, body gd3Body, auth gd3Auth) (*gd3Response, error) {
	envelope := gd3Envelope{Body: body}
	envelope.Header.Auth = auth
	data, err := xml.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gd3Namespace+".asmx", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	action := "MatchCDID"
	if body.Retrieve != nil {
		action = "RetrieveAlbum"
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+gd3Namespace+"/"+action+`"`)
	response, err := catalogRequest(p.client, req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	// SOAP 可能附带内嵌封面。只导入结构化资料，同时限制整个响应大小。
	const maxResponse = 16 << 20
	data, err = io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	var decoded gd3Response
	if len(data) > maxResponse || xml.Unmarshal(data, &decoded) != nil {
		return nil, gd3InvalidResponse()
	}
	return &decoded, nil
}
