package backup

import (
	"bytes"
	"context"
	"errors"
	"go.yaml.in/yaml/v3"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

// 只备份宿主确实审核的插件文件。目录中的临时文件、锁和任意其他文件都不进入备份。
func pluginOptionsPath(name string) bool {
	base, ok := strings.CutPrefix(name, "plugin-config/")
	if !ok || strings.ContainsAny(base, "/\\") {
		return false
	}
	id, ok := strings.CutSuffix(base, ".yaml")
	if !ok {
		return false
	}
	if databaseOptionIdentity(name) != nil {
		return true
	}
	if bundledplugin.Version(id) != "" {
		return true
	}
	if _, ok := pluginconfig.Lookup(id); ok {
		return true
	}
	for _, builtin := range plugincontrol.BuiltinCatalog() {
		if builtin.PluginID == id {
			return true
		}
	}
	return false
}

func databaseOptionIdentity(name string) *pluginproto.PluginIdentity {
	base, ok := strings.CutPrefix(name, "plugin-config/musicfs.plugin.storage.")
	if !ok {
		return nil
	}
	backend, ok := strings.CutSuffix(base, ".yaml")
	if !ok || backend == "" {
		return nil
	}
	driver, err := storage.Lookup(backend)
	if err != nil {
		return nil
	}
	return driver.Identity
}

func copyStateEntry(ctx context.Context, in *os.File, dst *os.Root, name string, limit int64) (File, error) {
	var content io.Reader = in
	if id := databaseOptionIdentity(name); id != nil {
		raw, err := io.ReadAll(io.LimitReader(in, limit+1))
		if err != nil || int64(len(raw)) > limit {
			return File{}, domain.Fail("INVALID_ARGUMENT", "Cannot read database plugin configuration")
		}
		// 数据库配置仅保留经过审核的字段。部署注释可能含有手工粘贴的凭据。
		raw, err = config.NormalizePluginOptionDocument(raw, id)
		if err != nil {
			return File{}, domain.Fail("INVALID_ARGUMENT", "Invalid database plugin configuration")
		}
		content = bytes.NewReader(raw)
	}
	return copyFile(ctx, content, dst, "state/"+name, limit)
}

// 恢复目标在完整性标记删除前不会启动。使用已经过滤授权、禁用的实例覆盖原文件中的部署字段。
func restoreInstances(dst *os.Root, p config.Plugin) error {
	if !filepath.IsLocal(p.PluginID+".yaml") || strings.ContainsAny(p.PluginID, "/\\\\") {
		return errors.New("invalid restored plugin ID")
	}
	dir := "data/plugin-config"
	if err := dst.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, p.PluginID+".yaml")
	fields := map[string]yaml.Node{}
	raw, err := dst.ReadFile(path)
	if err == nil {
		if err = yaml.Unmarshal(raw, &fields); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var instances yaml.Node
	if err = instances.Encode(p.Instances); err != nil {
		return err
	}
	fields["instances"] = instances
	raw, err = yaml.Marshal(fields)
	if err != nil {
		return err
	}
	return dst.WriteFile(path, raw, 0600)
}
