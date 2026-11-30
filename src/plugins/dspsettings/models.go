// Package dspsettings 定义处理器支持的插件参数格式。
package dspsettings

import (
	"github.com/fnMrRice/MusicFS-server/src/playback/audio"
)

type Options struct {
	Chain        []audio.NodeSpec `json:"chain"`
	OutputLayout string           `json:"outputLayout"`
	BufferFrames int              `json:"bufferFrames"`
}
