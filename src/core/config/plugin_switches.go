package config

import (
	"slices"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// 一次配置写入同时保存直接开关和失去最后一个必需权限提供者的使用者。
func setPluginSwitch(doc *Document, change Change) ([]string, error) {
	c := cloneConfig(doc.Config)
	before := ResolvePluginPermissions(c)
	if ResourcePlugin(change.PluginID) && change.InstanceID == "" {
		disabled := slices.DeleteFunc(c.DisabledResourcePlugins, func(id string) bool { return id == change.PluginID })
		if !change.Enabled {
			disabled = append(disabled, change.PluginID)
		}
		slices.Sort(disabled)
		c.DisabledResourcePlugins = disabled
		markPendingConfiguration(&c)
		if err := setNode(doc.Root.Content[0], "disabledResourcePlugins", disabled); err != nil {
			return nil, err
		}
	} else {
		target := enabledTarget(doc.Root, change.PluginID, change.InstanceID)
		if target == nil {
			return nil, domain.Fail("NOT_FOUND", "Configured plugin or instance not found")
		}
		if err := setNode(target, "enabled", change.Enabled); err != nil {
			return nil, err
		}
		for n := range c.Plugins {
			p := &c.Plugins[n]
			if p.PluginID != change.PluginID {
				continue
			}
			if change.InstanceID == "" {
				p.Enabled = change.Enabled
				break
			}
			for i := range p.Instances {
				if p.Instances[i].InstanceID == change.InstanceID {
					p.Instances[i].Enabled = change.Enabled
					break
				}
			}
		}
	}
	next := ResolvePluginPermissions(c)
	if change.Enabled {
		if len(next[change.PluginID].Missing) > 0 {
			return nil, domain.Fail("ACCESS_DENIED", "Required plugin permissions are unavailable")
		}
		return nil, nil
	}
	var affected []string
	for _, p := range c.Plugins {
		if p.PluginID == change.PluginID || !p.Enabled || len(before[p.PluginID].Missing) != 0 || len(next[p.PluginID].Missing) == 0 {
			continue
		}
		if err := setNode(enabledTarget(doc.Root, p.PluginID, ""), "enabled", false); err != nil {
			return nil, err
		}
		affected = append(affected, p.PluginID)
	}
	slices.Sort(affected)
	return affected, nil
}
