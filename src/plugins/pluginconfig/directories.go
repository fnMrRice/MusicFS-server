package pluginconfig

// DirectoryPolicy 由宿主装配时选定。根的来源和读写边界成组声明，部署文件和 Worker 均不能修改。
type DirectoryPolicy uint8

const (
	NoDirectories DirectoryPolicy = iota
	// InstanceDirectories 使用实例的目录授权，或部署声明的资源位置。
	InstanceDirectories
	// ReaderDirectories 使用本地读取器的 local:// 根和远程读取器的 resource:// 根。
	ReaderDirectories
	// ReadOnlyLocalDirectories 仅通过 resource:// 读取本地读取器的可读根。
	ReadOnlyLocalDirectories
)

func Directories(id string) DirectoryPolicy {
	registered.RLock()
	defer registered.RUnlock()
	return registered.items[id].Directories
}

// CanWriteBack 只判断来源类型是否允许写回。具体目录、字段和写权限仍需独立核验。
func (p DirectoryPolicy) CanWriteBack() bool {
	return p == InstanceDirectories || p == ReaderDirectories
}
