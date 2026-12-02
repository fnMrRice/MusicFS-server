package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

// NativeApproval 由部署者明确批准可信声明中要求的非沙箱运行，作用域仅限此份制品。
type NativeApproval struct {
	PluginID string `yaml:"pluginId" json:"pluginId"`
	SHA256   string `yaml:"sha256" json:"sha256"`
}

func (p Plugin) ExecutionMode() string {
	d, _ := pluginconfig.Lookup(p.PluginID)
	return d.Execution
}

// InProcess 只依据注册时固定的原生工厂判断，部署不能改变装配方式。
func (p Plugin) InProcess() bool {
	d, ok := pluginconfig.Lookup(p.PluginID)
	return ok && d.Execution == "native" && !d.ExternalNative
}

func wasmPath(dir, id string) string {
	if dir != "" {
		return filepath.Join(dir, id+".wasm")
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	base := filepath.Dir(exe)
	// 安装包的宿主位于 bin，开发构建的宿主位于输出目录根部。
	if strings.EqualFold(filepath.Base(base), "bin") {
		base = filepath.Dir(base)
	}
	return filepath.Join(base, "plugins", id+".wasm")
}

// 开发构建可能没有随包制品，实例保留待配置状态，获取制品时仍须核验摘要。
func (p Plugin) awaitingBundledWasm() bool {
	return p.PluginID == localFilesPluginID && p.ExecutionMode() == "sandbox" && p.SHA256 == "" &&
		bundledplugin.LocalFilesWasmSHA256 == ""
}

// ValidateStartupArtifacts 在打开数据库和监听端口前核验所有已启用的外部制品。
func (c Config) ValidateStartupArtifacts() error {
	for _, p := range c.Plugins {
		if !p.Enabled || p.InProcess() {
			continue
		}
		info, err := os.Stat(p.Executable)
		if err != nil {
			return fmt.Errorf("enabled plugin %s: %w", p.PluginID, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("enabled plugin %s: invalid artifact %s", p.PluginID, p.Executable)
		}
		if _, err := p.LoadArtifact(); err != nil {
			return fmt.Errorf("enabled plugin %s (%s): %w", p.PluginID, p.Executable, err)
		}
	}
	return nil
}

func (p Plugin) validateExecution() error {
	d, known := pluginconfig.Lookup(p.PluginID)
	if !known {
		return errors.New("unregistered plugin")
	}
	if err := p.Network.Validate(); err != nil {
		return err
	}
	mode := p.ExecutionMode()
	if p.PluginID == localFilesPluginID && bundledplugin.LocalFilesWasmSHA256 != "" && !strings.EqualFold(p.SHA256, bundledplugin.LocalFilesWasmSHA256) {
		return errors.New("local files artifact must match the SHA-256 included in this release")
	}
	if p.InProcess() {
		if p.Executable != "" || p.SHA256 != "" || len(p.Args) != 0 || p.Unsandboxed != nil {
			return errors.New("builtin plugins cannot select an external artifact or an unsandboxed approval")
		}
	} else {
		hash, err := hex.DecodeString(p.SHA256)
		if !p.awaitingBundledWasm() && (p.Executable == "" || strings.ContainsRune(p.Executable, 0) || err != nil || len(hash) != sha256.Size) {
			return errors.New("plugin artifact requires a path and SHA-256 digest")
		}
		switch mode {
		case "sandbox":
			if p.Unsandboxed != nil || len(p.Args) != 0 {
				return errors.New("plugin does not support this sandboxed deployment")
			}
		case "native":
			if !d.ExternalNative || p.Unsandboxed == nil || p.Unsandboxed.PluginID != p.PluginID || !strings.EqualFold(p.Unsandboxed.SHA256, p.SHA256) {
				return errors.New("unsandboxed execution requires a trusted declaration and deployment approval for this plugin ID and artifact digest")
			}
		default:
			return errors.New("plugin execution declaration is invalid")
		}
	}
	if mode != "sandbox" && (len(p.Network.HTTP)+len(p.Network.WebSocket)+len(p.Network.TCP)+len(p.Network.UDP) != 0) {
		return errors.New("brokered network grants require sandboxed execution")
	}
	return nil
}

// LoadArtifact 将同一份已核验字节交给执行器，防止核验和运行之间替换文件。
func (p Plugin) LoadArtifact() ([]byte, error) {
	if err := p.validateExecution(); err != nil {
		return nil, err
	}
	if p.InProcess() {
		return nil, errors.New("builtin plugin has no external artifact")
	}
	if p.awaitingBundledWasm() {
		return nil, errors.New("local files WebAssembly artifact requires a release build or an explicit executable and sha256")
	}
	limit := int64(16 << 20)
	if p.ExecutionMode() == "native" {
		limit = 128 << 20
	}
	f, err := os.Open(p.Executable)
	if err != nil {
		return nil, errors.New("cannot open plugin artifact")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, errors.New("plugin artifact type or size is invalid")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, errors.New("cannot read bounded plugin artifact")
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), p.SHA256) {
		return nil, errors.New("plugin artifact digest mismatch")
	}
	if p.ExecutionMode() == "sandbox" && !bytes.HasPrefix(data, []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
		return nil, errors.New("sandboxed plugin must be a WebAssembly module")
	}
	return data, nil
}

// 只有重启才能加载新的执行制品和授权。管理端的普通启停与实例设置仍按原有契约应用。
func samePluginAuthorities(a, b []Plugin) bool {
	project := func(items []Plugin) map[string]Plugin {
		result := make(map[string]Plugin)
		for _, p := range items {
			var files []Instance
			for _, i := range p.Instances {
				if len(i.FileAccess.ReadRoots)+len(i.FileAccess.WriteRoots) > 0 {
					files = append(files, Instance{InstanceID: i.InstanceID, FileAccess: i.FileAccess})
				}
			}
			if !p.InProcess() || len(files) != 0 {
				p.Enabled, p.Instances = false, files
				p.PermissionsResolved = nil
				p.Execution = p.ExecutionMode()
				result[p.PluginID] = p
			}
		}
		return result
	}
	return reflect.DeepEqual(project(a), project(b))
}

func clonePluginAuthority(p *Plugin) {
	p.Network.HTTP = slices.Clone(p.Network.HTTP)
	p.Network.WebSocket = slices.Clone(p.Network.WebSocket)
	p.Network.TCP = slices.Clone(p.Network.TCP)
	p.Network.UDP = slices.Clone(p.Network.UDP)
	if p.Unsandboxed != nil {
		approval := *p.Unsandboxed
		p.Unsandboxed = &approval
	}
}
