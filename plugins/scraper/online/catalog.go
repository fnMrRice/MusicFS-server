// Package online 装配各个在线刮削插件；每个插件自行声明所支持的资料。
package online

import (
	"net/http"
	"os"

	"github.com/fnMrRice/MusicFS-server/sdk/scraper"
)

type Credentials struct {
	AcoustIDKey, GD3Username, GD3Password string
}

func EnvironmentCredentials() Credentials {
	return Credentials{
		AcoustIDKey: os.Getenv("MUSICFS_ACOUSTID_API_KEY"),
		GD3Username: os.Getenv("MUSICFS_GD3_USERNAME"),
		GD3Password: os.Getenv("MUSICFS_GD3_PASSWORD"),
	}
}

func Catalog(client *http.Client, credentials Credentials) []scraper.Plugin {
	factories := []func(*http.Client) scraper.Plugin{
		MusicBrainz, CoverArtArchive, LRCLIB, ITunes, Bangumi, DLsite, NetEase, QQMusic,
		CTDB,
		func(client *http.Client) scraper.Plugin { return AcoustID(client, credentials.AcoustIDKey) },
		func(client *http.Client) scraper.Plugin {
			return GD3(client, credentials.GD3Username, credentials.GD3Password)
		},
	}
	plugins := make([]scraper.Plugin, 0, len(factories))
	for _, factory := range factories {
		plugins = append(plugins, configuredPlugin(client, factory))
	}
	return plugins
}
