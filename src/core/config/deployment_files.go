package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"go.yaml.in/yaml/v3"
)

// 部署字段与偏好保存在同一文件。宿主只装配已登记插件的部署字段。
func deploymentFile(dir, id string) (string, error) {
	if !pluginOptionID.MatchString(id) || !filepath.IsLocal(id+".yaml") {
		return "", errors.New("invalid plugin ID")
	}
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return "", errors.New("invalid plugin configuration directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return filepath.Join(dir, id+".yaml"), nil
}

func readDeploymentFile(path string) (*yaml.Node, error) {
	empty := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPluginOptionBytes {
		return nil, errors.New("invalid plugin deployment file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxPluginOptionBytes+1))
	if err != nil || len(raw) > maxPluginOptionBytes {
		return nil, errors.New("cannot read plugin deployment file")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one plugin configuration mapping")
	}
	return doc.Content[0], nil
}

func pluginDeployment(root *yaml.Node, dir string, overrideID string, override *yaml.Node) (string, error) {
	hash := sha256.New()
	locations := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	load := func(id string, plugin *yaml.Node) error {
		path, err := deploymentFile(dir, id)
		if err != nil {
			return err
		}
		var fields *yaml.Node
		if overrideID == id && override != nil {
			fields = override
		} else if fields, err = readDeploymentFile(path); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		seen := map[string]bool{}
		for n := 0; n < len(fields.Content); n += 2 {
			key, value := fields.Content[n].Value, fields.Content[n+1]
			if seen[key] {
				return fmt.Errorf("%s: duplicate field %s", id, key)
			}
			seen[key] = true
			switch key {
			case "revision", "preference", "configuration":
				continue
			case "instances", "locations":
				if value.Kind != yaml.SequenceNode {
					return fmt.Errorf("%s.%s must be a sequence", id, key)
				}
			default:
				return fmt.Errorf("%s: unknown plugin field %s", id, key)
			}
			if err := validateNodes(value, 1); err != nil {
				return err
			}
			if key == "instances" {
				if plugin == nil {
					return fmt.Errorf("%s does not have configurable instances", id)
				}
				if err := setNode(plugin, key, value); err != nil {
					return err
				}
			} else {
				if plugin != nil || id == local.PluginID {
					return fmt.Errorf("%s does not provide remote locations", id)
				}
				for _, loc := range value.Content {
					protocol := mappingValue(loc, "protocol")
					if protocol == nil {
						return fmt.Errorf("%s: missing location protocol", id)
					}
					reader, ok := resourceplugins.ForProtocol(protocol.Value)
					if !ok || reader.Descriptor().ID != id {
						return fmt.Errorf("%s does not provide protocol %s", id, protocol.Value)
					}
					locations.Content = append(locations.Content, loc)
				}
			}

		}
		return nil
	}
	if list := mappingValue(root, "plugins"); list != nil {
		for _, plugin := range list.Content {
			if id := mappingValue(plugin, "pluginId"); id != nil {
				if err := load(id.Value, plugin); err != nil {
					return "", err
				}
			}
		}
	}
	for _, reader := range resourceplugins.Builtins() {
		if err := load(reader.Descriptor().ID, nil); err != nil {
			return "", err
		}
	}
	if len(locations.Content) != 0 {
		if err := setNode(root, "resourceLocations", locations); err != nil {
			return "", err
		}
	}
	normalizeIdentityNodes(root)
	if err := fillDefaultInstances(root); err != nil {
		return "", err
	}
	// 计算实际装配值。首次写入默认实例和偏好时，部署修订保持稳定。
	add := func(id string, node *yaml.Node) error {
		var v any
		if err := node.Decode(&v); err != nil {
			return err
		}
		raw, err := yaml.Marshal(v)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s/%d:", id, len(raw))
		hash.Write(raw)
		return nil
	}
	if list := mappingValue(root, "plugins"); list != nil {
		for _, p := range list.Content {
			id, instances := mappingValue(p, "pluginId"), mappingValue(p, "instances")
			if id != nil && instances != nil {
				if err := add(id.Value, instances); err != nil {
					return "", err
				}
			}
		}
	}
	if err := add("locations", locations); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// 首次创建使用已同步的临时文件，替换前再次校验原内容。
func writeDeploymentFile(path string, raw, original []byte) error {
	verify := func() error {
		current, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) && original == nil {
			return nil
		}
		if err != nil || !bytes.Equal(current, original) {
			return errors.New("plugin configuration changed")
		}
		return nil
	}
	if original != nil {
		if raw == nil {
			if err := verify(); err != nil {
				return err
			}
			return os.Remove(path)
		}
		return atomicWriteConfig(path, raw, verify)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".plugin-deployment-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := verify(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), path)
}

func removeField(node *yaml.Node, key string) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content = append(node.Content[:i], node.Content[i+2:]...)
			return
		}
	}
}

func hostFields(root *yaml.Node) {
	removeField(root, "resourceLocations")
	if plugins := mappingValue(root, "plugins"); plugins != nil {
		for _, p := range plugins.Content {
			removeField(p, "instances")
		}
	}
}

// 开关写回原始宿主文档，只添加实际改动的条目，避免把自动发现的整个目录写回。
func hostSwitchDocument(doc *Document, change Change, dependents []string) ([]byte, error) {
	var host yaml.Node
	if err := yaml.Unmarshal(doc.Raw, &host); err != nil {
		return nil, err
	}
	root := host.Content[0]
	targets := dependents
	if change.InstanceID == "" {
		if ResourcePlugin(change.PluginID) {
			if err := setNode(root, "disabledResourcePlugins", mappingValue(doc.Root.Content[0], "disabledResourcePlugins")); err != nil {
				return nil, err
			}
		} else {
			targets = append([]string{change.PluginID}, dependents...)
		}
	}
	if len(targets) > 0 {
		list := mappingValue(root, "plugins")
		if list == nil {
			if mappingValue(root, "pluginBundle") == nil {
				if err := setNode(root, "pluginBundle", ""); err != nil {
					return nil, err
				}
			}
			if err := setNode(root, "plugins", []Plugin{}); err != nil {
				return nil, err
			}
		}
		for _, id := range targets {
			p := enabledTarget(root, id, "")
			if p == nil {
				var err error
				p, err = discoverBuiltin(mappingValue(root, "plugins"), nil, id)
				if err != nil {
					return nil, err
				}
			}
			enabled := mappingValue(enabledTarget(doc.Root, id, ""), "enabled")
			if err := setNode(p, "enabled", enabled); err != nil {
				return nil, err
			}
		}
	}
	return yaml.Marshal(&host)
}

// MarshalHostConfig 仅导出宿主管理的部署设置。
func MarshalHostConfig(c Config) ([]byte, error) {
	var root yaml.Node
	if err := root.Encode(c); err != nil {
		return nil, err
	}
	hostFields(&root)
	return yaml.Marshal(&root)
}
