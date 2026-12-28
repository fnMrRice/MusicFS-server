// Package contenttypes 管理已校验的内容类型声明，具体类型由装配层注入。
package contenttypes

import (
	"fmt"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// Plugin 将同一内容类型的声明和实现一起装配。专属目录只能由该插件自身提供。
type Plugin struct {
	contenttype.Descriptor
	History         func(contenttype.HistoryState) contenttype.History
	Organizer       contenttype.PackageOrganizer
	DedicatedSource bool
}

// Registry 创建后不可变，可由多个请求并发读取。
type Registry struct {
	plugins  []Plugin
	byID     map[string]int
	byPlugin map[string]bool
}

// New 按传入顺序注册内容类型；重复类型或重复插件身份均视为装配错误。
func New(plugins ...Plugin) (*Registry, error) {
	r := &Registry{
		plugins:  make([]Plugin, 0, len(plugins)),
		byID:     make(map[string]int, len(plugins)),
		byPlugin: make(map[string]bool, len(plugins)),
	}
	for _, p := range plugins {
		if err := p.Descriptor.Validate(); err != nil {
			return nil, err
		}
		if _, exists := r.byID[p.ID]; exists {
			return nil, fmt.Errorf("INVALID_ARGUMENT: duplicate content type id")
		}
		if r.byPlugin[p.PluginID] {
			return nil, fmt.Errorf("INVALID_ARGUMENT: duplicate content type plugin id")
		}
		if p.Library != nil && p.Library.SeparateHistory && p.History == nil {
			return nil, fmt.Errorf("INVALID_ARGUMENT: content type %s requires a history provider", p.ID)
		}
		if p.DedicatedSource && p.Organizer == nil {
			return nil, fmt.Errorf("INVALID_ARGUMENT: content type %s requires a package organizer", p.ID)
		}
		r.byID[p.ID] = len(r.plugins)
		r.byPlugin[p.PluginID] = true
		p.Descriptor = p.Descriptor.Clone()
		r.plugins = append(r.plugins, p)
	}
	return r, nil
}

// OrganizerFor 同时约束来源列表和直接请求。缺失身份或未装配的复合插件不能退回通用来源。
func (r *Registry) OrganizerFor(id string, source *pluginproto.PluginIdentity) contenttype.PackageOrganizer {
	if r == nil || source == nil || source.ID == "" || !slices.Contains(source.Types, pluginproto.TypeMusicSource) {
		return nil
	}
	i, ok := r.byID[id]
	if !ok {
		return nil
	}
	p := r.plugins[i]
	isContent := slices.Contains(source.Types, pluginproto.TypeContent)
	if p.DedicatedSource {
		if !isContent || p.PluginID != source.ID {
			return nil
		}
	} else if isContent || r.byPlugin[source.ID] {
		return nil
	}
	return p.Organizer
}

// List 返回按注册顺序排列的独立声明副本，空注册表返回空数组。
func (r *Registry) List() []contenttype.Descriptor {
	result := []contenttype.Descriptor{}
	if r == nil {
		return result
	}
	for _, descriptor := range r.plugins {
		result = append(result, descriptor.Clone())
	}
	return result
}

// Get 按稳定类型标识符查询，返回值的修改不会改变注册表。
func (r *Registry) Get(id string) (contenttype.Descriptor, bool) {
	if r == nil {
		return contenttype.Descriptor{}, false
	}
	index, ok := r.byID[id]
	if !ok {
		return contenttype.Descriptor{}, false
	}
	return r.plugins[index].Descriptor.Clone(), true
}
