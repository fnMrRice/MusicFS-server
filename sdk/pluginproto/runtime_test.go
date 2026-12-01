package pluginproto_test

import (
	"context"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestActivationBelongsToHostAndReturnsAnIndependentSnapshot(t *testing.T) {
	server, module := net.Pipe()
	host := pluginproto.NewPeer(t.Context(), server, server, "h-", nil)
	worker := pluginproto.NewPeer(t.Context(), module, module, "w-", nil)
	t.Cleanup(func() { host.Close(); worker.Close(); host.Wait(); worker.Wait() })
	values := pluginproto.Runtime{
		Execution:  "sandbox",
		Permission: map[string]pluginproto.PermissionGrant{"resource.file.read": {Granted: true, Scope: []string{"music"}}},
		Preference: map[string]any{"enabled": true}, Configuration: map[string]any{},
	}
	if _, ok := worker.RuntimeValues(); ok {
		t.Fatal("worker reported an activation before authorization")
	}
	if err := host.Activate(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	got, ok := worker.RuntimeValues()
	if !ok || got.Execution != values.Execution || got.Permission["resource.file.read"].Scope[0] != "music" {
		t.Fatalf("invalid activation snapshot: %+v", got)
	}
	got.Preference["enabled"] = false
	again, _ := worker.RuntimeValues()
	if again.Preference["enabled"] != true {
		t.Fatal("caller modified session grants")
	}
	if err := worker.Activate(t.Context(), values); err == nil {
		t.Fatal("worker activated the host")
	}
	if _, ok := host.RuntimeValues(); ok {
		t.Fatal("host accepted worker-supplied grants")
	}
}

// 插件在确认激活前即可响应其他消息，第一条合法回调不能依赖通信两端的调度顺序。
func TestPluginHostCallbacksRequireVerifiedActivation(t *testing.T) {
	server, module := net.Pipe()
	var handled atomic.Int32
	host := pluginproto.NewPluginHostPeer(t.Context(), server, server, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		handled.Add(1)
		return method, nil
	})
	t.Cleanup(func() { module.Close(); host.Close(); host.Wait() })
	if err := module.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	wire := pluginproto.NewFramer(module, module)
	request := func(id string) pluginproto.Envelope {
		t.Helper()
		if err := wire.Write(pluginproto.Envelope{ID: id, Method: "host.config.get", Params: json.RawMessage("{}")}); err != nil {
			t.Fatal(err)
		}
		response, err := wire.Read()
		if err != nil {
			t.Fatal(err)
		}
		if response.ID != id {
			t.Fatal("unexpected callback response", response)
		}
		return response
	}
	if result := request("w-1"); result.Error == nil || pluginproto.ErrorCode(result.Error) != "ACCESS_DENIED" || handled.Load() != 0 {
		t.Fatal("unverified callback reached host", result)
	}
	active := make(chan error, 1)
	go func() {
		active <- host.Activate(t.Context(), pluginproto.Runtime{Execution: "sandbox", Permission: map[string]pluginproto.PermissionGrant{}, Preference: map[string]any{}, Configuration: map[string]any{}})
	}()
	activation, err := wire.Read()
	if err != nil || activation.Method != "host.activate" {
		t.Fatal("expected host activation", activation, err)
	}
	if result := request("w-2"); result.Error != nil || string(result.Result) != `"host.config.get"` || handled.Load() != 1 {
		t.Fatal("authorized callback failed before acknowledgment", result)
	}
	if err = wire.Write(pluginproto.Envelope{ID: activation.ID, Result: json.RawMessage("{}")}); err != nil {
		t.Fatal(err)
	}
	if err = <-active; err != nil {
		t.Fatal(err)
	}
}
