package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
	"go.yaml.in/yaml/v3"
)

// PluginOptionFiles 保存当前部署的可信字段声明。每个文件只包含该插件的实际值。
type PluginOptionFiles struct {
	deployment   Config
	writeMu      sync.Mutex
	dir          string
	mu           sync.RWMutex
	declarations map[string]*pluginproto.PluginIdentity
}

type optionDocument struct {
	Instances yaml.Node `yaml:"instances,omitempty"`
	Locations yaml.Node `yaml:"locations,omitempty"`
	Revision  int64     `yaml:"revision"`
	// 使用无名映射，使 YAML 列表内的对象与 JSON 解码得到的 map[string]any 一致。
	Preference    map[string]any `yaml:"preference"`
	Configuration map[string]any `yaml:"configuration"`
}

var pluginOptionID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*(\.[a-zA-Z0-9_-]+)*$`)

const maxPluginOptionBytes = 1 << 20

func NewPluginOptionFiles(c Config) *PluginOptionFiles {
	return &PluginOptionFiles{deployment: c, dir: filepath.Join(c.DataRoot, "plugin-config"), declarations: map[string]*pluginproto.PluginIdentity{}}
}

func (f *PluginOptionFiles) Identity(id string) *pluginproto.PluginIdentity {
	if f == nil {
		return nil
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.declarations[id].Clone()
}

func (c Config) PluginOptionIdentity(id string) *pluginproto.PluginIdentity {
	return c.PluginOptions.Identity(id)
}

func (f *PluginOptionFiles) Register(identity *pluginproto.PluginIdentity) error {
	return f.register(identity, false)
}

// RegisterIdle 为闲置数据库发布元数据并补齐缺少的文件，已有配置留待展示或选用时校验。
func (f *PluginOptionFiles) RegisterIdle(identity *pluginproto.PluginIdentity) error {
	return f.register(identity, true)
}

func (f *PluginOptionFiles) register(identity *pluginproto.PluginIdentity, idle bool) error {
	if identity == nil || len(identity.ID) > 160 || !pluginOptionID.MatchString(identity.ID) || !filepath.IsLocal(identity.ID+".yaml") {
		return fmt.Errorf("invalid plugin settings identity")
	}
	if err := identity.IdentityOptions.Validate(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	prior := f.declarations[identity.ID]
	f.declarations[identity.ID] = identity.Clone()
	if err := f.initialize(identity, idle); err != nil {
		if prior == nil {
			delete(f.declarations, identity.ID)
		} else {
			f.declarations[identity.ID] = prior
		}
		return err
	}
	return nil
}

func normalizeOptions(fields []pluginproto.SettingDeclaration, supplied settings.Values) (settings.Values, error) {
	out := settings.Values{}
	for _, field := range fields {
		value, present := supplied[field.ID]
		if !present {
			value = field.Default
		}
		normalized, ok := field.NormalizeValue(value)
		if !ok {
			return nil, domain.Fail("INVALID_ARGUMENT", "Invalid value for plugin setting "+field.ID)
		}
		out[field.ID] = normalized
	}
	for id := range supplied {
		if _, ok := out[id]; !ok {
			return nil, domain.Fail("INVALID_ARGUMENT", "Unknown plugin setting "+id)
		}
	}
	return out, nil
}

func (d *optionDocument) normalize(id *pluginproto.PluginIdentity) error {
	var err error
	if d.Revision < 0 {
		return fmt.Errorf("invalid plugin settings revision")
	}
	d.Preference, err = normalizeOptions(id.Preference, d.Preference)
	if err == nil {
		d.Configuration, err = normalizeOptions(id.Configuration, d.Configuration)
	}
	return err
}

func (f *PluginOptionFiles) path(id string) string { return filepath.Join(f.dir, id+".yaml") }

func readOptions(path string, id *pluginproto.PluginIdentity) (optionDocument, [32]byte, error) {
	var doc optionDocument
	var digest [32]byte
	info, err := os.Lstat(path)
	if err != nil {
		return doc, digest, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPluginOptionBytes {
		return doc, digest, fmt.Errorf("invalid plugin settings file")
	}
	input, err := os.Open(path)
	if err != nil {
		return doc, digest, err
	}
	defer input.Close()
	raw, err := io.ReadAll(io.LimitReader(input, maxPluginOptionBytes+1))
	if err != nil || len(raw) > maxPluginOptionBytes {
		return doc, digest, fmt.Errorf("cannot read bounded plugin settings")
	}
	doc, err = decodePluginOptions(raw, id)
	return doc, sha256.Sum256(raw), err
}

func decodePluginOptions(raw []byte, id *pluginproto.PluginIdentity) (optionDocument, error) {
	var doc optionDocument
	if len(raw) > maxPluginOptionBytes {
		return doc, fmt.Errorf("cannot read bounded plugin settings")
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return doc, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return doc, fmt.Errorf("expected one plugin settings document")
	}
	if (doc.Instances.Kind != 0 || doc.Locations.Kind != 0) && strings.HasPrefix(id.ID, "musicfs.plugin.storage.") {
		return doc, errors.New("database plugin does not accept instances or locations")
	}
	err := doc.normalize(id)
	return doc, err
}

// NormalizePluginOptionDocument 根据审核声明重新编码配置值，备份时忽略自由文本注释。
func NormalizePluginOptionDocument(raw []byte, id *pluginproto.PluginIdentity) ([]byte, error) {
	doc, err := decodePluginOptions(raw, id)
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(doc)
}

func (f *PluginOptionFiles) initialize(id *pluginproto.PluginIdentity, idle bool) error {
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(f.dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("invalid plugin settings directory")
	}
	path := f.path(id.ID)
	check := func() error {
		if idle {
			_, err := os.Lstat(path)
			return err
		}
		_, _, err := readOptions(path, id)
		return err
	}
	err = check()
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
	if err = check(); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	doc := optionDocument{}
	for _, p := range f.deployment.Plugins {
		if p.PluginID != id.ID {
			continue
		}
		instances := make([]Instance, len(p.Instances))
		for i, inst := range p.Instances {
			instances[i] = Instance{InstanceID: inst.InstanceID, Enabled: inst.Enabled}
		}
		if err := doc.Instances.Encode(instances); err != nil {
			return err
		}
		break
	}
	if ResourcePlugin(id.ID) && id.ID != local.PluginID {
		if err := doc.Locations.Encode([]any{}); err != nil {
			return err
		}
	}
	if err = doc.normalize(id); err != nil {
		return err
	}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, ".plugin-options-")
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
	return replaceConfig(tmp.Name(), path)
}

func (c Config) PluginValues(ctx context.Context, id string) (map[string]any, map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	d := c.PluginOptionIdentity(id)
	if d == nil {
		return map[string]any{}, map[string]any{}, nil
	}
	doc, _, err := readOptions(c.PluginOptions.path(id), d)
	return doc.Preference, doc.Configuration, err
}

func (f *PluginOptionFiles) GetPluginSettings(ctx context.Context, owner, id string) (settings.Record, error) {
	if err := ctx.Err(); err != nil {
		return settings.Record{}, err
	}
	d := f.Identity(id)
	if owner != domain.LibraryScope || d == nil {
		return settings.Record{}, domain.Fail("ACCESS_DENIED", "Unknown plugin settings scope")
	}
	doc, _, err := readOptions(f.path(id), d)
	if err != nil {
		return settings.Record{}, err
	}
	for k, v := range doc.Configuration {
		doc.Preference[k] = v
	}
	return settings.Record{Revision: doc.Revision, Values: doc.Preference}, nil
}

func (f *PluginOptionFiles) PutPluginSettings(ctx context.Context, owner, id string, revision int64, values settings.Values) (settings.Record, error) {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	d := f.Identity(id)
	if owner != domain.LibraryScope || d == nil {
		return settings.Record{}, domain.Fail("ACCESS_DENIED", "Unknown plugin settings scope")
	}
	for _, v := range d.Configuration {
		if _, ok := values[v.ID]; ok {
			return settings.Record{}, domain.Fail("ACCESS_DENIED", "Plugin configuration is read-only")
		}
	}
	if err := ctx.Err(); err != nil {
		return settings.Record{}, err
	}
	path := f.path(id)
	unlock, err := lockConfig(path)
	if err != nil {
		return settings.Record{}, err
	}
	defer unlock()
	doc, digest, err := readOptions(path, d)
	if err != nil {
		return settings.Record{}, err
	}
	if doc.Revision != revision {
		return settings.Record{}, domain.Fail("CONFLICT", "Plugin settings changed")
	}
	doc.Preference, err = normalizeOptions(d.Preference, values)
	if err != nil {
		return settings.Record{}, err
	}
	if id == local.PluginID {
		if err := f.deployment.validateFilePreferences(doc.Preference); err != nil {
			return settings.Record{}, err
		}
	}
	doc.Revision++
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return settings.Record{}, err
	}
	if len(raw) > maxPluginOptionBytes {
		return settings.Record{}, domain.Fail("INVALID_ARGUMENT", "Plugin settings exceed the file size limit")
	}
	err = atomicWriteConfig(path, raw, func() error {
		_, current, err := readOptions(path, d)
		if err != nil {
			return err
		}
		if current != digest {
			return domain.Fail("CONFLICT", "Plugin settings changed")
		}
		return ctx.Err()
	})
	if err != nil {
		return settings.Record{}, err
	}
	return settings.Record{Revision: doc.Revision, Values: doc.Preference}, nil
}
