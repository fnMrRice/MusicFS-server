package config

// AudioChannelsConfig 是声道转换插件的启动配置，影响编码与客户端协商。
type AudioChannelsConfig struct {
	Enabled      bool   `yaml:"enabled,omitempty" json:"enabled"`
	OutputLayout string `yaml:"outputLayout,omitempty" json:"outputLayout,omitempty"`
}

func (c AudioChannelsConfig) RequiresProcessing() bool {
	return c.Enabled && (c.OutputLayout == "5.1" || c.OutputLayout == "7.1")
}
