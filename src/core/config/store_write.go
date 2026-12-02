package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"maps"
	"os"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"go.yaml.in/yaml/v3"
)

// SetEnabled persists desired state only. It never claims the runtime has changed.
func (s *Store) SetEnabled(ctx context.Context, change Change) (Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Operation{}, err
	}
	if s.journal == nil {
		return Operation{}, domain.Fail("CONFIG_READ_ONLY", "Configuration writes require a durable journal")
	}
	if len(change.IdempotencyKey) < 8 || len(change.IdempotencyKey) > 128 || len(change.ExpectedRevision) != 64 {
		return Operation{}, domain.Fail("INVALID_ARGUMENT", "Expected revision and idempotency key are required")
	}
	unlock, err := lockConfig(s.document.Path)
	if err != nil {
		return Operation{}, domain.Fail("CONFIG_READ_ONLY", "Configuration cannot be locked for writing")
	}
	defer unlock()
	old, found, err := s.journal.FindConfigOperation(ctx, s.document.Path, change.IdempotencyKey)
	if err != nil {
		return Operation{}, err
	}
	digest := changeDigest(change)
	if found {
		if old.Digest != digest {
			return Operation{}, domain.Fail("CONFLICT", "Idempotency key has different parameters")
		}
		return old, nil
	}
	if change.ExpectedRevision != s.document.Revision {
		return Operation{}, domain.Fail("PRECONDITION_FAILED", "Configuration revision changed")
	}
	if err := s.checkDisk(); err != nil {
		return Operation{}, err
	}
	current, err := readDocument(s.document.Path, s.overrides, &s.document.Config)
	if err != nil {
		return Operation{}, err
	}
	if current.Revision != s.document.Revision {
		return Operation{}, domain.Fail("PRECONDITION_FAILED", "Plugin configuration changed")
	}
	doc := current
	var affected []string
	if change.Settings != nil {
		node := enabledTarget(doc.Root, change.PluginID, change.InstanceID)
		if node == nil {
			return Operation{}, domain.Fail("NOT_FOUND", "Configured plugin or instance not found")
		}
		if pluginconfig.SupportsDirectories(change.PluginID) {
			if err := validateLocalSettings(ctx, doc.Config, change); err != nil {
				return Operation{}, err
			}
		}
		if err := applyInstanceSettings(doc, change, node); err != nil {
			return Operation{}, err
		}
	} else if affected, err = setPluginSwitch(doc, change); err != nil {
		return Operation{}, err
	}
	var fields *yaml.Node
	var file string
	var updated []byte
	var original []byte
	if change.InstanceID != "" {
		dir := filepath.Join(doc.Config.DataRoot, "plugin-config")
		file, err = deploymentFile(dir, change.PluginID)
		if err != nil {
			return Operation{}, err
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Operation{}, err
		}
		unlockFile, err := lockConfig(file)
		if err != nil {
			return Operation{}, err
		}
		defer unlockFile()
		fields, err = readDeploymentFile(file)
		if err != nil {
			return Operation{}, err
		}
		original, err = os.ReadFile(file)
		if err != nil && !os.IsNotExist(err) {
			return Operation{}, err
		}
		if err := setNode(fields, "instances", mappingValue(enabledTarget(doc.Root, change.PluginID, ""), "instances")); err != nil {
			return Operation{}, err
		}
		updated, err = yaml.Marshal(fields)
		if err != nil || len(updated) > maxPluginOptionBytes {
			return Operation{}, domain.Fail("INVALID_ARGUMENT", "Invalid plugin configuration size")
		}
	}
	host := doc.Raw
	if change.InstanceID == "" || len(affected) != 0 {
		if !canWriteConfig(doc.Path) {
			return Operation{}, domain.Fail("CONFIG_READ_ONLY", "Configuration file or directory is not writable")
		}
		host, err = hostSwitchDocument(doc, change, affected)
		if err != nil {
			return Operation{}, err
		}
	}
	next, err := parseDeployment(host, doc.Path, s.overrides, &s.document.Config, change.PluginID, fields)
	if err != nil {
		return Operation{}, domain.Fail("INVALID_ARGUMENT", "Plugin settings do not satisfy the configuration schema")
	}
	op := Operation{AffectedPlugins: affected, ID: domain.NewID(), Key: change.IdempotencyKey, Digest: digest, ConfigPath: doc.Path,
		PreviousRevision: s.document.Revision, NextRevision: next.Revision, PluginID: change.PluginID,
		InstanceID: change.InstanceID, Enabled: change.Enabled, Status: "prepared"}
	if err := s.journal.BeginConfigOperation(ctx, op); err != nil {
		return Operation{}, err
	}
	if err = s.checkDisk(); err == nil {
		err = ctx.Err()
	}
	grouped := file != "" && !bytes.Equal(host, doc.Raw)
	if err == nil && grouped {
		if err = prepareDeploymentTransaction(doc, change.PluginID, original, updated, host); err != nil {
			return op, err
		}
	}
	if err == nil && file != "" {
		err = writeDeploymentFile(file, updated, original)
	}
	if err == nil && !bytes.Equal(host, doc.Raw) {
		err = atomicWriteConfig(doc.Path, host, func() error {
			disk, err := os.ReadFile(doc.Path)
			if err != nil || !bytes.Equal(disk, doc.Raw) {
				return domain.Fail("CONFIG_NOT_APPLIED", "Host configuration changed")
			}
			return ctx.Err()
		})
		if err != nil && file != "" {
			if restore := writeDeploymentFile(file, original, updated); restore != nil {
				return op, domain.Fail("TEMPORARY_FAILURE", "Cannot roll back plugin configuration; reload required")
			}
		}
	}
	if err != nil {
		// The journal remains prepared if the outcome is uncertain (for example fsync failure).
		return op, err
	}
	if grouped {
		if err := os.Remove(doc.Path + ".pending"); err != nil {
			return op, err
		}
	}
	s.document = next
	op.Status = "saved"
	if err := s.journal.SetConfigOperationStatus(ctx, op.ID, op.Status); err != nil {
		return op, domain.Fail("TEMPORARY_FAILURE", "Configuration was saved; journal confirmation requires recovery")
	}
	return op, nil
}

func (s *Store) checkDisk() error {
	f, err := os.Open(s.document.Path)
	if err != nil {
		return domain.Fail("CONFIG_NOT_APPLIED", "Configuration on disk is unavailable; reload or restart first")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || sha256.Sum256(raw) != sha256.Sum256(s.document.Raw) {
		return domain.Fail("CONFIG_NOT_APPLIED", "Configuration on disk changed; reload or restart first")
	}
	c := s.document.Config
	var root yaml.Node
	if yaml.Unmarshal(raw, &root) != nil || discoverBundle(root.Content[0]) != nil {
		return domain.Fail("CONFIG_NOT_APPLIED", "Invalid configuration on disk")
	}
	revision, err := pluginDeployment(root.Content[0], filepath.Join(c.DataRoot, "plugin-config"), "", nil)
	if err != nil || revision != s.document.DeploymentRevision {
		return domain.Fail("CONFIG_NOT_APPLIED", "Plugin deployment changed; restart or reload first")
	}
	options, err := c.DatabaseOptions(c.Storage.Backend)
	if err != nil || !maps.Equal(c.Storage.Options, options) {
		return domain.Fail("CONFIG_NOT_APPLIED", "Database plugin configuration changed; restart is required")
	}
	return nil
}

func enabledTarget(root *yaml.Node, plugin, instance string) *yaml.Node {
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	list := mappingValue(root, "plugins")
	if list == nil {
		return nil
	}
	for _, item := range list.Content {
		id := mappingValue(item, "pluginId")
		if id == nil || id.Value != plugin {
			continue
		}
		if instance == "" {
			return item
		}
		instances := mappingValue(item, "instances")
		if instances != nil {
			for _, child := range instances.Content {
				id := mappingValue(child, "instanceId")
				if id != nil && id.Value == instance {
					return child
				}
			}
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
