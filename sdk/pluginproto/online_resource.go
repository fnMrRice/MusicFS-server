package pluginproto

// OnlineResourceOrigin 只携带协议和主机。签名路径和查询参数保留在读取插件中。
type OnlineResourceOrigin struct {
	Context Context `json:"context"`
	Origin  string  `json:"origin"`
}
