package config

import (
	"context"
	"os"
	"strings"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"go.yaml.in/yaml/v3"
)

const cdInstanceName = "cdrip"

// 仅发现随包目录中登记的插件。
var bundledPlugins = []struct{ id, instance string }{
	{"musicfs.plugin.source.localfiles", "local"},
	{cdalbum.PluginID, cdInstanceName},
	{"musicfs.plugin.decoder.ffmpeg", "audio-default"},
	{"musicfs.plugin.decoder.ncm", "ncm-default"},
	{"musicfs.scraper.local", "scraper-local"},
	{"musicfs.plugin.source.netease", "netease-public"},
	{"musicfs.plugin.source.qqmusic", "qq-public"},
	{"musicfs.plugin.source.applemusic", "apple-public"},
	{"musicfs.plugin.source.bilibili", "bilibili-public"},
}

// 从宿主清单补齐内存中的插件目录，实例由各插件文件提供。
func discoverBundle(root *yaml.Node) error {
	list := mappingValue(root, "plugins")
	discoverAll := list == nil || mappingValue(root, "pluginBundle") != nil
	if list == nil {
		if err := setNode(root, "plugins", []Plugin{}); err != nil {
			return err
		}
		list = mappingValue(root, "plugins")
	}
	if list.Kind != yaml.SequenceNode {
		return nil // The ordinary shape validator reports malformed input.
	}
	for _, entry := range bundledPlugins {
		var node *yaml.Node
		for _, p := range list.Content {
			if id := mappingValue(p, "pluginId"); id != nil && id.Value == entry.id {
				node = p
				break
			}
		}
		// CD 作品和抓轨目录共用一个插件，其余来源由显式清单决定。
		if node == nil && !discoverAll && entry.id != cdalbum.PluginID {
			continue
		}
		var err error
		node, err = discoverBuiltin(list, node, entry.id)
		if err != nil {
			return err
		}

	}
	return nil
}

// 所有插件的实例声明到齐后才分配默认 ID，避免占用其他插件的 ID。
func fillDefaultInstances(root *yaml.Node) error {
	list := mappingValue(root, "plugins")
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil
	}
	used := map[string]bool{}
	for _, p := range list.Content {
		if instances := mappingValue(p, "instances"); instances != nil {
			for _, i := range instances.Content {
				if id := mappingValue(i, "instanceId"); id != nil {
					used[strings.ToLower(id.Value)] = true
				}
			}
		}
	}

	for _, entry := range bundledPlugins {
		node := enabledTarget(root, entry.id, "")
		if node == nil {
			continue
		}
		instances := mappingValue(node, "instances")
		if instances == nil || (entry.id == cdalbum.PluginID && instances.Kind == yaml.SequenceNode && len(instances.Content) == 0) {
			if err := setNode(node, "instances", []Instance{defaultInstance(entry.instance, used)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func markPendingConfiguration(c *Config) {
	for pi := range c.Plugins {
		p := &c.Plugins[pi]
		for ii, i := range p.Instances {
			p.Instances[ii] = c.PreparedInstance(*p, i)
		}
	}
}

// PreparedInstance 以这次装配的资源开关和实际部署制品重新核对实例设置。
func (c Config) PreparedInstance(p Plugin, i Instance) Instance {
	i.PendingConfiguration = !p.InProcess() && (!regularExecutable(p.Executable) || p.awaitingBundledWasm())
	i = c.BindDirectoryInstance(p.PluginID, i)
	switch {
	case pluginconfig.SupportsDirectories(p.PluginID):
		if len(i.Config.MusicRoots) == 0 {
			i.PendingConfiguration = true
		}
		for _, root := range i.Config.MusicRoots {
			b, err := BindDirectory(i, root.Path)
			if err != nil {
				i.PendingConfiguration = true
			} else if b.Location.Protocol == "file" {
				handle, openErr := OpenDirectory(context.Background(), i, root.Path)
				if openErr != nil {
					i.PendingConfiguration = true
				} else {
					handle.Close()
				}
			}
		}
	case pluginconfig.NeedsAudioTools(p.PluginID):
		for _, path := range []string{i.Config.FFmpegPath, i.Config.FFprobePath} {
			if !regularExecutable(path) {
				i.PendingConfiguration = true
			}
		}
	}
	return i
}
func regularExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (p Plugin) CanStart(i Instance) bool {
	return p.Enabled && i.Enabled && !p.awaitingConfiguration(i) && (p.PermissionsResolved == nil || len(p.PermissionsResolved.Missing) == 0)
}

func (p Plugin) Pending(i Instance) bool {
	return p.Enabled && i.Enabled && p.awaitingConfiguration(i) && (p.PermissionsResolved == nil || len(p.PermissionsResolved.Missing) == 0)
}

func (p Plugin) awaitingConfiguration(i Instance) bool {
	return i.PendingConfiguration || p.PluginID == cdalbum.PluginID && len(i.Config.MusicRoots) == 0
}
