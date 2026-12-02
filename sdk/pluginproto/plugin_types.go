package pluginproto

// 插件类型描述业务用途，同一个实现可以声明多个用途。
const (
	TypeMusicSource         = "music-source"
	TypeContent             = "content-type"
	TypeResourceAcquisition = "resource-acquisition"
	TypeAudioCodec          = "audio-codec"
	TypeAudioAnalysis       = "audio-analysis"
	TypeMetadata            = "metadata"
	TypeScraper             = "scraper"
	TypeDatabase            = "database"
	TypeAudioDSP            = "audio-dsp"
)

func validPluginType(kind string) bool {
	switch kind {
	case TypeMusicSource, TypeContent, TypeResourceAcquisition, TypeAudioCodec, TypeAudioAnalysis,
		TypeMetadata, TypeScraper, TypeDatabase, TypeAudioDSP:
		return true
	default:
		return false
	}
}
