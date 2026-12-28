package plugins_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum/provider"
	"github.com/fnMrRice/MusicFS-server/plugins/source/localfiles"
	"github.com/fnMrRice/MusicFS-server/plugins/source/localfiles/descriptor"
	"github.com/fnMrRice/MusicFS-server/sdk/inprocess"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

// 通过实际握手比对独立构造的声明。共享目录协议不会让两个来源互换身份。
func TestDirectoryWorkerManifestsMatchTrustedDeclarations(t *testing.T) {
	for _, tc := range []struct {
		id, other string
		run       inprocess.Runner
	}{
		{descriptor.PluginID, cdalbum.PluginID, localfiles.Run},
		{cdalbum.PluginID, descriptor.PluginID, provider.Run},
	} {
		t.Run(tc.id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			worker := inprocess.Start(ctx, tc.run)
			peer := pluginproto.NewPluginHostPeer(ctx, worker.Output, worker.Input, nil)
			defer func() {
				peer.Close()
				worker.Close()
				<-worker.Done
			}()
			hello := pluginproto.Hello{ProtocolVersion: pluginproto.ProtocolVersion,
				InstanceID: "b1548e96-3081-5c9c-8376-bf290e369d51", Nonce: "fixture", ConfigRevision: "1"}
			var ready pluginproto.Ready
			if err := peer.Call(ctx, "host.hello", hello, &ready); err != nil {
				t.Fatal(err)
			}
			if ready.InstanceID != hello.InstanceID || ready.Nonce != hello.Nonce {
				t.Fatal("worker did not bind the handshake to the instance")
			}
			m := ready.Manifest
			if err := pluginconfig.ValidateManifest(m, tc.id, "provider"); err != nil {
				t.Fatal(err)
			}
			if m.PluginVersion != pluginconfig.Version(tc.id) || !reflect.DeepEqual(m.Configuration, pluginconfig.Configuration(tc.id)) {
				t.Fatal("worker version or import settings differ from the trusted declaration")
			}
			if pluginconfig.ValidateManifest(m, tc.other, "provider") == nil {
				t.Fatal("worker identity accepted for another provider")
			}
			m.Plugin.Execution = pluginconfig.Identity(tc.other).Execution
			if pluginconfig.ValidateManifest(m, tc.id, "provider") == nil {
				t.Fatal("worker changed execution permissions")
			}
		})
	}
}
