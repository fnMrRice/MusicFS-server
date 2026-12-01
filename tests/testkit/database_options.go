package testkit

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"go.yaml.in/yaml/v3"
)

// WriteDatabasePluginConfig 为测试部署写入数据库插件的只读配置。
func WriteDatabasePluginConfig(t *testing.T, dataRoot, backend string, options map[string]string) {
	t.Helper()
	configuration := make(map[string]any, len(options))
	for key, value := range options {
		if key == "port" {
			port, err := strconv.Atoi(value)
			if err != nil {
				t.Fatal(err)
			}
			configuration[key] = port
		} else {
			configuration[key] = value
		}
	}
	data, err := yaml.Marshal(map[string]any{"revision": 1, "configuration": configuration})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataRoot, "plugin-config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "musicfs.plugin.storage."+backend+".yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
