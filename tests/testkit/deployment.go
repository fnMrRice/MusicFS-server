package testkit

import (
	"os"
	"path/filepath"
	"testing"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginid"
	"go.yaml.in/yaml/v3"
)

// DeploymentFixture 把同一个测试场景中的实例和位置分别写入其插件文件，返回宿主 YAML。
func DeploymentFixture(t testing.TB, raw []byte, host string) []byte {
	t.Helper()
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Content) != 1 {
		return raw
	}
	field := func(n *yaml.Node, key string) *yaml.Node {
		if n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
		return nil
	}
	take := func(n *yaml.Node, key string) *yaml.Node {
		if n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				v := n.Content[i+1]
				n.Content = append(n.Content[:i], n.Content[i+2:]...)
				return v
			}
		}
		return nil
	}
	root := doc.Content[0]
	data := "data"
	if d := field(root, "dataRoot"); d != nil {
		data = d.Value
	}
	if d := os.Getenv("MUSICFS_DATA_ROOT"); d != "" {
		data = d
	}
	if !filepath.IsAbs(data) {
		data = filepath.Join(filepath.Dir(host), data)
	}
	relative, err := filepath.Rel(os.TempDir(), data)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		t.Fatal("fixture dataRoot must be in a temporary directory")
	}
	dir := filepath.Join(data, "plugin-config")
	changed := false
	write := func(id, key string, v *yaml.Node) {
		t.Helper()
		if !filepath.IsLocal(id + ".yaml") {
			t.Fatal("invalid fixture plugin ID")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, id+".yaml")
		fields := map[string]yaml.Node{}
		if b, e := os.ReadFile(file); e == nil {
			if e = yaml.Unmarshal(b, &fields); e != nil {
				t.Fatal(e)
			}
		}
		fields[key] = *v
		b, err := yaml.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
		changed = true
	}
	if list := field(root, "plugins"); list != nil {
		for _, p := range list.Content {
			if id := field(p, "pluginId"); id != nil {
				if v := take(p, "instances"); v != nil {
					write(pluginid.Canonical(id.Value), "instances", v)
				}
			}
		}
	}
	if list := field(root, "resourceLocations"); list != nil && list.Kind == yaml.SequenceNode && len(list.Content) > 0 {
		groups := map[string]*yaml.Node{}
		for _, loc := range list.Content {
			protocol := field(loc, "protocol")
			if protocol == nil || protocol.Value == "file" {
				return raw
			}
			reader, ok := resourceplugins.ForProtocol(protocol.Value)
			if !ok {
				return raw
			}
			id := reader.Descriptor().ID
			if groups[id] == nil {
				groups[id] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			}
			groups[id].Content = append(groups[id].Content, loc)
		}
		take(root, "resourceLocations")
		for id, v := range groups {
			write(id, "locations", v)
		}
	}
	if !changed {
		return raw
	}
	b, err := yaml.Marshal(&doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
