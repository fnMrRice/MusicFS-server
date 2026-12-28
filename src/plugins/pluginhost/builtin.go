package pluginhost

import (
	"fmt"
	"sync"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum/provider"
	localdescriptor "github.com/fnMrRice/MusicFS-server/plugins/source/localfiles/descriptor"
	"github.com/fnMrRice/MusicFS-server/sdk/inprocess"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

const defaultDirectoryPlugin = localdescriptor.PluginID

var directoryRunners = struct {
	sync.RWMutex
	items map[string]inprocess.Runner
}{items: map[string]inprocess.Runner{cdalbum.PluginID: provider.Run}}

// RegisterBuiltin 注册可信目录型 Provider；目录访问仍通过受限宿主通道执行。
func RegisterBuiltin(id string, run inprocess.Runner) error {
	d, ok := pluginconfig.Lookup(id)
	if run == nil || !ok || d.Directories == pluginconfig.NoDirectories || d.Execution != "native" || d.ExternalNative {
		return fmt.Errorf("invalid directory provider registration")
	}
	directoryRunners.Lock()
	defer directoryRunners.Unlock()
	if _, ok := directoryRunners.items[id]; ok {
		return fmt.Errorf("directory provider is already registered")
	}
	directoryRunners.items[id] = run
	return nil
}

func directoryRunner(id string) inprocess.Runner {
	directoryRunners.RLock()
	defer directoryRunners.RUnlock()
	return directoryRunners.items[id]
}
