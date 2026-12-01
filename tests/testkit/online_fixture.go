package testkit

import (
	"sync"
	"testing"

	onlineplugins "github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

const HostFixturePlatform = "host-fixture"
const IdentityFixturePlatform = "identity-fixture"
const ResultFixturePlatform = "result-fixture"

// OnlineFixtureDescriptor 让各个协议测试进程使用单独登记的身份。
func OnlineFixtureDescriptor(platform string) pluginproto.OnlineDescriptor {
	d := onlineplugins.Describe(online.Netease)
	d.Platform = platform
	d.Plugin.ID = pluginproto.OnlinePluginID(platform)
	d.Plugin.Name = "Fixture Music"
	d.Plugin.LocalizedNames = map[string]string{"zh-Hans": "测试音乐", "fr": "Musique de test"}
	d.Plugin.IdentityOptions = pluginproto.DefaultIdentityOptions(d.Plugin.ID, d.Plugin.Types)
	return d
}

var registerOnlineFixtures = sync.OnceValue(func() error {
	for _, platform := range []string{HostFixturePlatform, IdentityFixturePlatform, ResultFixturePlatform} {
		d := OnlineFixtureDescriptor(platform)
		if err := pluginconfig.Register(pluginconfig.Declaration{ID: d.Plugin.ID, Execution: "native", ExternalNative: true, Version: "0.1.0", Role: "provider", SourceType: pluginproto.SourceNetwork, Platform: platform, SupportsMultipleInstances: true, Identity: d.Plugin}); err != nil {
			return err
		}
	}
	return nil
})

func OnlineFixtureApproval(t testing.TB, platform, digest string) *config.NativeApproval {
	t.Helper()
	if err := registerOnlineFixtures(); err != nil {
		t.Fatal(err)
	}
	return &config.NativeApproval{PluginID: pluginproto.OnlinePluginID(platform), SHA256: digest}
}
