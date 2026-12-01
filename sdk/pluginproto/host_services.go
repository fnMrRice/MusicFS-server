package pluginproto

import "context"

// Configuration 读取本次装配提供给当前插件实例的配置。
func (p *Peer) Configuration(ctx context.Context, out any) error {
	return p.Call(ctx, "host.config.get", struct{}{}, out)
}

// DatabaseGet 读取实例私有库中的一个键。命名空间由宿主绑定。
func (p *Peer) DatabaseGet(ctx context.Context, key string) (StateValue, error) {
	var value StateValue
	err := p.Call(ctx, "host.database.get", map[string]string{"key": key}, &value)
	return value, err
}
