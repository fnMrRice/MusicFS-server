package config

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"go.yaml.in/yaml/v3"
)

// discoverBuiltin 只从编译内置目录补齐配置，不依赖外部插件程序存在。
func discoverBuiltin(list, node *yaml.Node, id string) (*yaml.Node, error) {
	if node == nil {
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if err := setNode(node, "pluginId", id); err != nil {
			return nil, err
		}
		list.Content = append(list.Content, node)
		if err := setNode(node, "enabled", true); err != nil {
			return nil, err
		}
	}
	return node, nil
}

func discoverDefaultInstance(node *yaml.Node, name string, used map[string]bool) error {
	if mappingValue(node, "instances") != nil {
		return nil
	}
	id := instanceid.Canonical(name)
	for used[id] {
		name += "-builtin"
		id = instanceid.Canonical(name)
	}
	used[id] = true
	return setNode(node, "instances", []Instance{{InstanceID: id, Enabled: true}})
}

// NormalizeRuntime 根据受信发布声明绑定随包制品，并补齐日志默认值。
func (c *Config) NormalizeRuntime() {
	slices.Sort(c.DisabledResourcePlugins)
	for pi := range c.Plugins {
		p := &c.Plugins[pi]
		p.Execution = p.ExecutionMode()
		if p.PluginID == localFilesPluginID && p.ExecutionMode() == "sandbox" && p.Executable == "" {
			p.Executable = localFilesWasmPath()
			if p.SHA256 == "" {
				p.SHA256 = bundledplugin.LocalFilesWasmSHA256
			}
		}
		for ii := range p.Instances {
			p.Instances[ii].FileAccess = p.Instances[ii].FileAccess.normalized()
			p.Instances[ii] = c.BindDirectoryInstance(p.PluginID, p.Instances[ii])
		}
	}
	c.BindPluginPermissions()
	c.Logging = c.Logging.normalized(c.DataRoot)
	// 旧配置中的服务端音效不会进入播放或插件运行时。
	c.AudioDSP = AudioDSPConfig{}
	c.AudioChannels = AudioChannelsConfig{}
}
