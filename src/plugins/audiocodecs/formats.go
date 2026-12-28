// Package audiocodecs 组合已安装编解码插件的识别能力，不包含任何文件格式规则。
package audiocodecs

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"

	"github.com/fnMrRice/MusicFS-server/sdk/audioformat"
	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
)

var registrations = struct {
	sync.RWMutex
	decoders   []audioformat.Decoder
	positions  map[string]int
	registry   *audioformat.Registry
	inspectors map[string]func(string, int64) (audiotypes.Metadata, error)
}{
	positions:  map[string]int{},
	registry:   &audioformat.Registry{},
	inspectors: map[string]func(string, int64) (audiotypes.Metadata, error){},
}

func Register(decoder audioformat.Decoder, inspectors map[string]func(string, int64) (audiotypes.Metadata, error)) error {
	decoder.Extensions = slices.Clone(decoder.Extensions)
	decoder.PackageExtensions = slices.Clone(decoder.PackageExtensions)
	if _, err := audioformat.NewChain(decoder); err != nil {
		return err
	}
	registrations.Lock()
	defer registrations.Unlock()
	if _, ok := registrations.positions[decoder.PluginID]; ok {
		return fmt.Errorf("duplicate audio decoder registration")
	}
	for mime, inspect := range inspectors {
		if mime == "" || inspect == nil || registrations.inspectors[mime] != nil {
			return fmt.Errorf("invalid audio inspector registration")
		}
	}
	// 注册成功后一次性发布新快照。探测与解码都以声明顺序交给 SDK 稳定排序。
	detectors := make([]audioformat.Detector, 0, len(registrations.decoders)+1)
	for _, d := range registrations.decoders {
		detectors = append(detectors, d.Detector)
	}
	registry, err := audioformat.New(append(detectors, decoder.Detector)...)
	if err != nil {
		return err
	}
	registrations.registry = registry
	registrations.positions[decoder.PluginID] = len(registrations.decoders)
	registrations.decoders = append(registrations.decoders, decoder)
	for mime, inspect := range inspectors {
		registrations.inspectors[mime] = inspect
	}
	return nil
}

// DefaultRegistry 共享官方插件声明的只读注册表，包括未启用解码实例的格式识别。
// 识别成功不代表解码实例已启用；播放和分析仍须经过实例生命周期授权。
func DefaultRegistry() *audioformat.Registry {
	registrations.RLock()
	defer registrations.RUnlock()
	return registrations.registry
}

func registeredDecoders() ([]audioformat.Decoder, map[string]int) {
	registrations.RLock()
	defer registrations.RUnlock()
	return slices.Clone(registrations.decoders), maps.Clone(registrations.positions)
}

func InspectNative(mime, path string, size int64) (audiotypes.Metadata, error) {
	registrations.RLock()
	inspect := registrations.inspectors[mime]
	registrations.RUnlock()
	if inspect == nil {
		return audiotypes.Metadata{}, audioformat.ErrUnsupported
	}
	return inspect(path, size)
}

func Detect(input io.ReaderAt, size int64) (audioformat.Match, bool, error) {
	return DefaultRegistry().Detect(input, size)
}
