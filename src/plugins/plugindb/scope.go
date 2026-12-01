package plugindb

import (
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginid"
)

// ValidateScope 验证私有状态的当前插件标识和实例 UUID，供两个后端和备份共用。
func ValidateScope(plugin, instance string) error {
	if plugin == "" || strings.ContainsRune(plugin, 0) || pluginid.Canonical(plugin) != plugin || !instanceid.Valid(instance) {
		return domain.Fail("ACCESS_DENIED", "Invalid plugin database scope")
	}
	return nil
}

// HostKey 标记宿主管理数据，其中可能包含真实目录及授权范围。
func HostKey(key string) bool { return strings.HasPrefix(key, "host-") }
