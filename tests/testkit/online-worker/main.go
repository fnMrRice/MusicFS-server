// This synthetic worker is compiled only by tests, never by release scripts.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func main() {
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "bad-url" || args[0] == "bad-scope") {
		badWorker(args[0])
		return
	}
	os.Exit(2)
}

func badWorker(mode string) {
	var hello pluginproto.OnlineHello
	peer := pluginproto.NewPeer(context.Background(), os.Stdin, os.Stdout, "w-", func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == "host.hello" {
			if err := pluginproto.DecodeOnline(raw, &hello); err != nil {
				return nil, err
			}
			return pluginproto.Ready{InstanceID: hello.InstanceID, Nonce: hello.Nonce, Manifest: pluginproto.Manifest{PluginID: pluginproto.OnlinePluginID(testkit.ResultFixturePlatform), Plugin: testkit.OnlineFixtureDescriptor(testkit.ResultFixturePlatform).Plugin, SupportsMultipleInstances: true, PluginVersion: "0.1.0", ProtocolVersion: "1.0", SourceType: "network", Roles: []string{"provider"}, Capabilities: pluginproto.OnlineCapabilities(testkit.OnlineFixtureDescriptor(testkit.ResultFixturePlatform)), Systems: []string{runtime.GOOS}, Architectures: []string{runtime.GOARCH}, MaxMessageBytes: pluginproto.MaxMessageBytes, MaxPageItems: online.MaxPageItems}}, nil
		}
		if method == "provider.online.describe" {
			var r pluginproto.OnlineScope
			_ = json.Unmarshal(raw, &r)
			return pluginproto.OnlineResult[pluginproto.OnlineDescriptor]{Context: r.Context, Value: testkit.OnlineFixtureDescriptor(testkit.ResultFixturePlatform)}, nil
		}
		if method == "provider.online.account" {
			var r pluginproto.OnlineAccount
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, err
			}
			return pluginproto.OnlineResult[online.AccountResult]{Context: r.Context, Value: online.AccountResult{View: online.AccountView{State: "signedIn", AccountID: "fixture-account", Revision: "fixture-revision"}}}, nil
		}
		var r pluginproto.OnlineSearch
		_ = json.Unmarshal(raw, &r)
		if strings.Contains(mode, "scope") {
			r.Context.UserID = "another-owner"
		}

		track := online.Track{ExternalID: "42", Title: "Fixture", Artists: []string{}, SourceURL: "https://music.163.com/song?id=42", PlaybackAvailability: "unknown"}
		encoded, _ := json.Marshal(track)
		sum := sha256.Sum256(encoded)
		track.MetadataDigest = fmt.Sprintf("%x", sum)
		page := online.SearchPage{Kind: "tracks", Tracks: []online.Track{track}, Albums: []online.Album{}, Artists: []online.Artist{}, Playlists: []online.Playlist{}, Consistency: online.Unversioned, ObservedAt: time.Now().UTC()}

		if strings.Contains(mode, "url") {
			page.Tracks[0].SourceURL = "http://127.0.0.1/private"
		}
		return pluginproto.OnlineResult[online.SearchPage]{Context: r.Context, Value: page}, nil
	})
	<-peer.Done()
}
