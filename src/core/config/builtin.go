package config

import (
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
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

func defaultInstance(name string, used map[string]bool) Instance {
	id := instanceid.Canonical(name)
	for used[id] {
		name += "-builtin"
		id = instanceid.Canonical(name)
	}
	used[id] = true
	return Instance{InstanceID: id, Enabled: true}
}

// 直接以 Config 启动时也补齐声明为常驻的实例，保留已保存的启用状态。
func (c *Config) ensureDefaultInstances() {
	used := map[string]bool{}
	for _, p := range c.Plugins {
		for _, i := range p.Instances {
			used[strings.ToLower(i.InstanceID)] = true
		}
	}
	for _, entry := range pluginconfig.DefaultInstances() {
		if !entry.Ensure {
			continue
		}
		index := slices.IndexFunc(c.Plugins, func(p Plugin) bool { return p.PluginID == entry.PluginID })
		if index < 0 {
			index = len(c.Plugins)
			c.Plugins = append(c.Plugins, Plugin{PluginID: entry.PluginID, Enabled: true})
		}
		if len(c.Plugins[index].Instances) == 0 {
			c.Plugins[index].Instances = []Instance{defaultInstance(entry.Name, used)}
		}
	}
}

// NormalizeRuntime 根据受信发布声明绑定随包制品，并补齐日志默认值。
func (c *Config) NormalizeRuntime() {
	c.ensureDefaultInstances()
	slices.Sort(c.DisabledResourcePlugins)
	for pi := range c.Plugins {
		p := &c.Plugins[pi]
		d, _ := pluginconfig.Lookup(p.PluginID)
		p.Execution = d.Execution
		if p.Execution == "sandbox" && p.Executable == "" {
			p.Executable = wasmPath(c.PluginBundle, p.PluginID)
			if d.BundledWasmSHA256 != nil && p.SHA256 == "" {
				p.SHA256 = d.BundledWasmSHA256()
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
