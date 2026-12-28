package pluginconfig

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// Declaration 由可信装配代码注册；Worker 的自述不能自行扩大宿主权限。
type Declaration struct {
	// 编译时装配声明可执行的制品类型。非沙箱运行还须部署者单独批准。
	Execution                               string
	ExternalNative                          bool
	ID, Role, SourceType, Platform, Version string
	SupportsMultipleInstances               bool
	Directories                             DirectoryPolicy
	AudioTools, AudioProcessing, Settings   bool
	DefaultInstance                         string
	EnsureInstance                          bool
	BundledWasmSHA256                       func() string
	Identity                                *pluginproto.PluginIdentity
	Configuration                           func() *pluginproto.Configuration
}

var registered = struct {
	sync.RWMutex
	items    map[string]Declaration
	defaults []InstanceDefault
}{items: map[string]Declaration{}}

// InstanceDefault 按可信注册顺序发现默认实例。Ensure 仅补齐缺失项，保留显式启停状态。
type InstanceDefault struct {
	PluginID, Name string
	Ensure         bool
}

func DefaultInstances() []InstanceDefault {
	registered.RLock()
	defer registered.RUnlock()
	return slices.Clone(registered.defaults)
}

func Register(d Declaration) error {
	switch d.Directories {
	case NoDirectories, InstanceDirectories, ReaderDirectories, ReadOnlyLocalDirectories:
	default:
		return fmt.Errorf("invalid directory policy")
	}
	if (d.EnsureInstance || d.DefaultInstance != "") && !instanceid.Valid(instanceid.Canonical(d.DefaultInstance)) {
		return fmt.Errorf("invalid plugin default instance")
	}
	directories := d.Directories != NoDirectories
	switch d.Execution {
	case "sandbox":
		if d.ExternalNative || !directories {
			return fmt.Errorf("invalid sandbox execution declaration")
		}
	case "native":
		if d.BundledWasmSHA256 != nil || d.ExternalNative && !directories && d.Platform == "" {
			return fmt.Errorf("invalid native execution declaration")
		}
	default:
		return fmt.Errorf("invalid plugin execution declaration")
	}
	if d.Identity == nil || d.Identity.Validate(d.ID) != nil || !pluginproto.ValidPluginVersion(d.Version) || (d.Role != "provider" && d.Role != "audio" && d.Role != "scraper") {
		return fmt.Errorf("invalid plugin registration")
	}
	if d.Role == "provider" && d.SourceType != pluginproto.SourceLocal && d.SourceType != pluginproto.SourceNetwork || d.Role != "provider" && d.SourceType != "" {
		return fmt.Errorf("invalid registered source type")
	}
	if directories && (d.Role != "provider" || d.SourceType != pluginproto.SourceLocal || d.Configuration == nil) ||
		d.Platform != "" && (d.Role != "provider" || d.SourceType != pluginproto.SourceNetwork) ||
		(d.AudioTools || d.AudioProcessing) && d.Role != "audio" {
		return fmt.Errorf("invalid registered plugin capabilities")
	}
	if d.Configuration != nil {
		declaration := d.Configuration()
		if declaration == nil || declaration.Validate() != nil {
			return fmt.Errorf("invalid registered import configuration")
		}
		raw, err := json.Marshal(declaration)
		if err != nil {
			return err
		}
		d.Configuration = func() *pluginproto.Configuration {
			var copy pluginproto.Configuration
			_ = json.Unmarshal(raw, &copy)
			return &copy
		}
	}
	if d.Identity.Execution != d.Execution {
		return fmt.Errorf("plugin identity and execution declaration disagree")
	}
	d.Identity = d.Identity.Clone()
	registered.Lock()
	defer registered.Unlock()
	if _, ok := registered.items[d.ID]; ok {
		return fmt.Errorf("plugin is already registered")
	}
	registered.items[d.ID] = d
	if d.DefaultInstance != "" {
		registered.defaults = append(registered.defaults, InstanceDefault{PluginID: d.ID, Name: d.DefaultInstance, Ensure: d.EnsureInstance})
	}
	return nil
}

func Lookup(id string) (Declaration, bool) {
	registered.RLock()
	defer registered.RUnlock()
	d, ok := registered.items[id]
	d.Identity = d.Identity.Clone()
	return d, ok
}
