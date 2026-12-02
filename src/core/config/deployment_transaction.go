package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// 停用最后一个提供权限的实例时，实例开关和依赖插件的宿主开关必须一同生效。
// 记录只在这类跨文件写入期间存在；服务中断后按磁盘内容完成或取消该次写入。
type deploymentTransaction struct {
	PluginID                       string
	OldHost, OldPlugin, NextPlugin [32]byte
	Host                           []byte
}

func prepareDeploymentTransaction(doc *Document, id string, previous, updated, host []byte) error {
	record := deploymentTransaction{id, sha256.Sum256(doc.Raw), sha256.Sum256(previous), sha256.Sum256(updated), host}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeDeploymentFile(doc.Path+".pending", raw, nil)
}

func recoverDeploymentTransaction(path string, overrides map[string]string) error {
	marker := path + ".pending"
	info, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2*MaxDocumentBytes {
		return errors.New("invalid pending plugin transaction")
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return errors.New("plugin deployment update in progress")
	}
	defer unlock()
	f, err := os.Open(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var record deploymentTransaction
	if err = json.NewDecoder(io.LimitReader(f, 2*MaxDocumentBytes)).Decode(&record); err != nil || len(record.Host) > MaxDocumentBytes {
		return errors.New("invalid pending plugin update")
	}
	f.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if bytes.Equal(raw, record.Host) {
		return os.Remove(marker)
	}
	if sha256.Sum256(raw) != record.OldHost {
		return errors.New("host configuration changed during pending plugin update")
	}
	c := defaults()
	var host struct {
		DataRoot string `yaml:"dataRoot"`
	}
	if err = yaml.Unmarshal(raw, &host); err != nil {
		return err
	}
	if host.DataRoot != "" {
		c.DataRoot = host.DataRoot
	}
	if err = applyOverrides(&c, overrides); err != nil {
		return err
	}
	resolvePaths(&c, filepath.Dir(path))
	file, err := deploymentFile(filepath.Join(c.DataRoot, "plugin-config"), record.PluginID)
	if err != nil {
		return err
	}
	unlockPlugin, err := lockConfig(file)
	if err != nil {
		return err
	}
	defer unlockPlugin()
	fields, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	switch sha256.Sum256(fields) {
	case record.NextPlugin:
		if err = atomicWriteConfig(path, record.Host, func() error { return nil }); err != nil {
			return err
		}
	case record.OldPlugin:
	default:
		return errors.New("plugin configuration changed during pending update")
	}
	return os.Remove(marker)
}
