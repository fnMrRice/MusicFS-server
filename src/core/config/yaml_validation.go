package config

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"go.yaml.in/yaml/v3"
)

func nodeError(node *yaml.Node, field, message string) error {
	return fmt.Errorf("configuration %s at line %d column %d: %s", field, node.Line, node.Column, message)
}

func validateNodes(node *yaml.Node, depth int) error {
	if depth > 32 {
		return nodeError(node, "document", "nesting exceeds 32 levels")
	}
	if node.Anchor != "" || node.Kind == yaml.AliasNode {
		return nodeError(node, "document", "anchors and aliases are not supported")
	}
	switch node.Tag {
	case "!!str", "!!int", "!!float", "!!bool", "!!map", "!!seq":
	default:
		return nodeError(node, "document", "null, merge keys and unsupported tags or scalar types are not allowed")
	}
	if node.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "<<" {
				return nodeError(key, "document", "mapping keys must be ordinary strings")
			}
			if seen[key.Value] {
				return nodeError(key, "document", "duplicate mapping key")
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := validateNodes(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

type fieldShape struct {
	tag      string
	fields   map[string]fieldShape
	items    *fieldShape
	values   *fieldShape
	required []string
}

var stringShape = fieldShape{tag: "!!str"}
var intShape = fieldShape{tag: "!!int"}
var boolShape = fieldShape{tag: "!!bool"}

func sequenceShape(item fieldShape) fieldShape { return fieldShape{tag: "!!seq", items: &item} }
func mappingShape(fields map[string]fieldShape, required ...string) fieldShape {
	return fieldShape{tag: "!!map", fields: fields, required: required}
}

func validateShape(node *yaml.Node, shape fieldShape, path string) error {
	if shape.tag == "resourcePath" || shape.tag == "cdResourcePath" {
		if _, _, err := splitResourcePath(node.Value); node.Tag != "!!str" || err != nil {
			return nodeError(node, path, "expected a reader root or one of its subdirectories")
		}
		if shape.tag == "cdResourcePath" && IsLocalReaderPath(node.Value) {
			return nodeError(node, path, "CD directories require resource:// followed by a local reader root ID")
		}
		return nil
	}
	if shape.tag == "number" {
		if node.Tag != "!!int" && node.Tag != "!!float" {
			return nodeError(node, path, "expected a finite number")
		}
		value, err := strconv.ParseFloat(node.Value, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nodeError(node, path, "expected a finite number")
		}
		return nil
	}
	if node.Tag != shape.tag {
		return nodeError(node, path, "invalid field type")
	}
	if shape.tag == "!!bool" && node.Value != "true" && node.Value != "false" {
		return nodeError(node, path, "boolean must be true or false")
	}
	if shape.tag == "!!int" {
		value, err := strconv.ParseInt(node.Value, 10, 64)
		if err != nil || strconv.FormatInt(value, 10) != node.Value {
			return nodeError(node, path, "integer must use canonical decimal notation")
		}
	}
	if shape.tag == "!!seq" {
		for _, item := range node.Content {
			if err := validateShape(item, *shape.items, path+"[]"); err != nil {
				return err
			}
		}
	}
	if shape.tag == "!!map" && shape.fields != nil {
		seen := map[string]bool{}
		for i := 0; i < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			field, ok := shape.fields[key.Value]
			if !ok {
				return nodeError(key, path, "unknown field")
			}
			seen[key.Value] = true
			if err := validateShape(value, field, path+"."+key.Value); err != nil {
				return err
			}
		}
		for _, required := range shape.required {
			if !seen[required] {
				return nodeError(node, path+"."+required, "required field is missing")
			}
		}
	}
	if shape.tag == "!!map" && shape.values != nil {
		for i := 0; i < len(node.Content); i += 2 {
			if err := validateShape(node.Content[i+1], *shape.values, path+"."+node.Content[i].Value); err != nil {
				return err
			}
		}
	}
	return nil
}

func yamlField(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func validateDocumentShape(root *yaml.Node) error {
	instance := mappingShape(map[string]fieldShape{
		"fileAccess": mappingShape(map[string]fieldShape{"readRoots": sequenceShape(stringShape), "writeRoots": sequenceShape(stringShape)}),
		"instanceId": stringShape, "name": stringShape,
		"enabled": boolShape, "config": {tag: "!!map"}, "importDefaults": importDefaultsShape(),
		"permissions": mappingShape(map[string]fieldShape{"readDirectories": sequenceShape(stringShape)}, "readDirectories"),
	}, "instanceId", "config")
	plugin := mappingShape(map[string]fieldShape{
		"pluginId": stringShape, "executable": stringShape, "sha256": stringShape,
		"unsandboxed": mappingShape(map[string]fieldShape{"pluginId": stringShape, "sha256": stringShape}, "pluginId", "sha256"),
		"network":     mappingShape(map[string]fieldShape{"http": sequenceShape(stringShape), "websocket": sequenceShape(stringShape), "tcp": sequenceShape(stringShape), "udp": sequenceShape(stringShape)}),
		"args":        sequenceShape(stringShape),
		"enabled":     boolShape, "instances": sequenceShape(instance),
	}, "pluginId", "instances")
	shape := mappingShape(map[string]fieldShape{
		"disabledResourcePlugins": sequenceShape(stringShape),
		"disableCommentPosting":   boolShape,
		"resourceLocations": sequenceShape(mappingShape(map[string]fieldShape{
			"id": stringShape, "protocol": stringShape, "root": stringShape, "host": stringShape,
			"port": intShape, "username": stringShape, "passwordEnv": stringShape, "domain": stringShape,
			"uid": intShape, "gid": intShape,
		}, "id", "protocol", "root")),
		"discovery": mappingShape(map[string]fieldShape{"enabled": boolShape, "origin": stringShape}),
		"storage":   storageShape(), "logging": loggingShape(),
		"pluginBundle":  stringShape,
		"configVersion": intShape, "listen": stringShape, "dataRoot": stringShape,
		"mediaRoot": stringShape, "cacheRoot": stringShape, "webRoot": stringShape,
		"allowLoopbackHttp": boolShape, "allowedOrigins": sequenceShape(stringShape),
		"tlsCert": stringShape, "tlsKey": stringShape, "plugins": sequenceShape(plugin),
		"maxSessions": intShape, "maxProcessing": intShape, "maxCacheBytes": intShape,
		"hashing": mappingShape(map[string]fieldShape{
			"auto": boolShape, "maxConcurrent": intShape, "bytesPerSecond": intShape,
		}),
		"fingerprinting": mappingShape(map[string]fieldShape{
			"enabled": boolShape, "fpcalcPath": stringShape, "fpcalcSha256": stringShape,
			"maxConcurrent": intShape, "timeoutSeconds": intShape,
		}),
		"metadata": mappingShape(map[string]fieldShape{
			"automatic": mappingShape(map[string]fieldShape{
				"enabled": boolShape, "instancePriority": sequenceShape(stringShape),
				"fields": sequenceShape(stringShape), "languages": sequenceShape(stringShape),
			}),
		}),
		"writeBack": mappingShape(map[string]fieldShape{
			"enabled": boolShape, "allowOverwrite": boolShape, "maxFileBytes": intShape,
			"roots": sequenceShape(mappingShape(map[string]fieldShape{
				"instanceId": stringShape, "rootId": stringShape, "fields": sequenceShape(stringShape),
			}, "instanceId", "rootId", "fields")),
		}),
	}, "configVersion")
	if err := validateShape(root, shape, "config"); err != nil {
		return err
	}
	if err := validateLoggingNodes(root); err != nil {
		return err
	}
	if version := yamlField(root, "configVersion"); version.Value != "1" {
		return nodeError(version, "config.configVersion", "unsupported configuration version")
	}
	plugins := yamlField(root, "plugins")
	if plugins == nil {
		return nil
	}
	for _, plugin := range plugins.Content {
		id := yamlField(plugin, "pluginId")
		var settings fieldShape
		if pluginconfig.Role(id.Value) == "" {
			return nodeError(id, "config.plugins[].pluginId", "unsupported plugin")
		}
		switch {
		case pluginconfig.SupportsDirectories(id.Value):
			pathShape := stringShape
			if id.Value == localFilesPluginID {
				pathShape = fieldShape{tag: "resourcePath"}
			} else if id.Value == cdalbum.PluginID {
				pathShape = fieldShape{tag: "cdResourcePath"}
			}
			musicRoot := mappingShape(map[string]fieldShape{"id": stringShape, "name": stringShape, "path": pathShape, "importDefaults": importDefaultsShape()}, "id", "name", "path")
			settings = mappingShape(map[string]fieldShape{"musicRoots": sequenceShape(musicRoot), "watch": watchShape()})
		case pluginconfig.NeedsAudioTools(id.Value):
			settings = mappingShape(map[string]fieldShape{"ffmpegPath": stringShape, "ffprobePath": stringShape})
		default:
			settings = mappingShape(map[string]fieldShape{})
		}
		for _, instance := range yamlField(plugin, "instances").Content {
			if err := validateShape(yamlField(instance, "config"), settings, "config.plugins[].instances[].config"); err != nil {
				return err
			}
		}
	}
	return nil
}

// 移除旧版本部署文件中的账号及播放端选项。新配置和写回结果只保留服务端设置。
func discardRetiredSettings(root *yaml.Node) {
	drop := func(node *yaml.Node, keys ...string) {
		if node == nil || node.Kind != yaml.MappingNode {
			return
		}
		fields := node.Content[:0]
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if slices.Contains(keys, key) {
				continue
			}
			fields = append(fields, node.Content[i], node.Content[i+1])
		}
		node.Content = fields
	}
	drop(root, "audioDSP", "audioChannels", "sessionTtlSeconds")
	plugins := mappingValue(root, "plugins")
	if plugins == nil || plugins.Kind != yaml.SequenceNode {
		return
	}
	for _, plugin := range plugins.Content {
		if plugin.Kind != yaml.MappingNode {
			continue
		}
		instances := mappingValue(plugin, "instances")
		if instances == nil || instances.Kind != yaml.SequenceNode {
			continue
		}
		for _, instance := range instances.Content {
			drop(instance, "ownerUserId")
		}
	}
}
