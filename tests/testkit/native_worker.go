package testkit

import (
	"os"
	"sync"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

const NativeFixtureID = "test.source.native-fixture"

func NativeFixtureIdentity() *pluginproto.PluginIdentity {
	types := []string{"music-source"}
	return &pluginproto.PluginIdentity{IdentityOptions: pluginproto.DirectorySourceIdentityOptions(), ID: NativeFixtureID, Execution: "native", Name: "Test provider", Desc: "Directory protocol fixture.", Types: types, LocalizedNames: map[string]string{"zh-Hans": "测试本地音乐", "fr": "Musique locale"}, Features: []string{"directory-source"}}
}

var registerFixture = sync.OnceValue(func() error {
	return pluginconfig.Register(pluginconfig.Declaration{ID: NativeFixtureID, Execution: "native", ExternalNative: true, Version: "1.0.0", Role: "provider", SourceType: pluginproto.SourceLocal, Directories: pluginconfig.InstanceDirectories, Configuration: pluginconfig.LocalFiles, Identity: NativeFixtureIdentity()})
})

// NativeFixtureApproval 将故障注入进程限制到测试专用的身份和摘要。
func NativeFixtureApproval(t testing.TB, digest string) *config.NativeApproval {
	t.Helper()
	if err := registerFixture(); err != nil {
		t.Fatal(err)
	}
	return &config.NativeApproval{PluginID: NativeFixtureID, SHA256: digest}
}

// NativeWorkerArtifact 仅供直接测试宿主协议的原生夹具使用，生产装配统一由部署审批读取制品。
func NativeWorkerArtifact(t testing.TB, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
