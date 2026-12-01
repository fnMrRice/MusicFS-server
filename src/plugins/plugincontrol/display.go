package plugincontrol

import (
	"context"
	"maps"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"

	"github.com/fnMrRice/MusicFS-server/sdk/plugindisplay"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

// SnapshotFor 汇总全部实例的账号展示名和数量。
func (m *Manager) SnapshotFor(ctx context.Context) Snapshot {
	snapshot := m.Snapshot()
	m.mu.Lock()
	names := make(map[string]func(context.Context, string) string)
	accounts := make(map[string]func(context.Context, string) string)
	counts := make(map[string]func() *plugindisplay.Count)
	for id, runtime := range m.runtimes {
		if runtime.hooks.InstanceName != nil {
			names[id] = runtime.hooks.InstanceName
		}
		if runtime.hooks.AccountName != nil {
			accounts[id] = runtime.hooks.AccountName
		}
		if pluginconfig.SupportsDirectories(runtime.plugin.PluginID) {
			count := directoryCount(runtime.plugin.PluginID, runtime.instance)
			counts[id] = func() *plugindisplay.Count { return count.Clone() }
		} else if runtime.hooks.DisplayCount != nil {
			counts[id] = runtime.hooks.DisplayCount
		}
	}
	m.mu.Unlock()
	for pi := range snapshot.Items {
		instances := make([]Instance, 0, len(snapshot.Items[pi].Instances))
		for _, instance := range snapshot.Items[pi].Instances {
			if resolve := names[instance.InstanceID]; resolve != nil && ctx.Err() == nil {
				if name := resolve(ctx, domain.LibraryScope); name != "" {
					instance.Name = name
				}
			}
			if resolve := accounts[instance.InstanceID]; resolve != nil && ctx.Err() == nil {
				instance.AccountName = resolve(ctx, domain.LibraryScope)
			}
			instances = append(instances, instance)
		}
		snapshot.Items[pi].Instances = instances
		snapshot.Items[pi].DisplayCount = collectDisplayCount(instances, counts)
	}
	return snapshot
}

func directoryCount(pluginID string, instance config.Instance) *plugindisplay.Count {
	if pluginID == "musicfs.plugin.source.localfiles" {
		return &plugindisplay.Count{Value: int64(len(instance.Config.MusicRoots)), Unit: "music directories", LocalizedUnits: map[string]string{
			"zh": "个音乐目录", "zh-Hans": "个音乐目录", "zh-Hant": "個音樂目錄", "ja": "個の音楽ディレクトリ",
		}}
	}
	return &plugindisplay.Count{Value: int64(len(config.AllowedDirectories(instance))), Unit: "allowed directories", LocalizedUnits: map[string]string{
		"zh": "个允许访问的目录", "zh-Hans": "个允许访问的目录", "zh-Hant": "個允許存取的目錄", "ja": "個のアクセス許可ディレクトリ",
	}}
}

// Counts are collected only after scope filtering and outside the manager lock.
// A partial total is misleading, so every visible runtime must supply valid,
// consistently labelled plugin data. An empty scope has no plugin-owned count.
func collectDisplayCount(instances []Instance, hooks map[string]func() *plugindisplay.Count) *plugindisplay.Count {
	var total *plugindisplay.Count
	for _, instance := range instances {
		resolve := hooks[instance.InstanceID]
		if resolve == nil {
			return nil
		}
		count := resolve()
		if count == nil || count.Validate() != nil {
			return nil
		}
		if total == nil {
			total = count.Clone()
			continue
		}
		if total.Unit != count.Unit || !maps.Equal(total.LocalizedUnits, count.LocalizedUnits) || count.Value > plugindisplay.MaxValue-total.Value {
			return nil
		}
		total.Value += count.Value
	}
	return total
}
