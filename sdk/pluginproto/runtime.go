package pluginproto

import (
	"context"
	"encoding/json"
)

// Runtime 是宿主完成身份和授权核验后发给插件的生效值。Scope 只含可使用的逻辑资源或网络目标。
type Runtime struct {
	Execution     string                     `json:"execution"`
	Permission    map[string]PermissionGrant `json:"permission"`
	Preference    map[string]any             `json:"preference"`
	Configuration map[string]any             `json:"configuration"`
}

type PermissionGrant struct {
	Granted bool     `json:"granted"`
	Scope   []string `json:"scope,omitempty"`
}

// Activate 只在宿主完成该实例的握手验证后调用。
func (p *Peer) Activate(ctx context.Context, values Runtime) error {
	if p.prefix != "h-" {
		return Failure("ACCESS_DENIED", "Only the host can activate a plugin")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 身份和授权已核验。在发送激活帧前开放回调，插件读到生效值即可回调，无需等待确认帧往返。
	p.callbacksReady.Store(true)
	err := p.Call(ctx, "host.activate", values, nil)
	if err != nil && p.guardCallbacks {
		p.callbacksReady.Store(false)
		p.fail(err)
	}
	return err
}

// RuntimeValues 返回当前会话最后一次由宿主确认的模式、权限和设置的独立副本。
func (p *Peer) RuntimeValues() (Runtime, bool) {
	p.mu.Lock()
	raw := p.runtimeValues
	p.mu.Unlock()
	var runtime Runtime
	if len(raw) == 0 {
		return runtime, false
	}
	err := json.Unmarshal(raw, &runtime)
	return runtime, err == nil
}

func (p *Peer) receiveActivation(raw json.RawMessage) (any, error) {
	var state Runtime
	if strictDeclarationJSON(raw, &state) != nil || (state.Execution != "sandbox" && state.Execution != "native") || state.Permission == nil || state.Preference == nil || state.Configuration == nil {
		return nil, Failure("PROTOCOL_MISMATCH", "Invalid plugin activation")
	}
	p.mu.Lock()
	p.runtimeValues = raw
	p.mu.Unlock()
	return struct{}{}, nil
}
