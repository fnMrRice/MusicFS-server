package bootstrap

import (
	"context"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/plugins/tags/flac"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/metadata/writeback"
	"github.com/fnMrRice/MusicFS-server/src/metadata/writebackhost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/src/storage"
	"github.com/fnMrRice/MusicFS-server/src/storage/mediastore"
)

func writeBackPolicy(c config.Config, runtimes []library.Runtime, _ bool) writeback.Policy {
	policy := writeback.Policy{Enabled: c.WriteBack.Enabled, MaxFileBytes: c.WriteBack.MaxFileBytes}
	for i := range runtimes {
		r := &runtimes[i]
		r.WriteBack = map[string]library.RootWriteBack{}
		if r.Plugin == nil || !pluginconfig.Directories(r.Plugin.ID).CanWriteBack() {
			continue
		}
		roots := map[string]sourceaccess.RootConfig{}
		if r.Worker != nil && r.Worker.Access != nil {
			for _, root := range r.Worker.Access.Roots() {
				if root.Location.Protocol != "" && root.Location.Protocol != "file" {
					continue
				}
				roots[root.ID] = root
			}
		}
		for id := range r.RootNames {
			cap := library.RootWriteBack{Formats: []string{}, Fields: []string{}}
			var granted []string
			for _, g := range c.WriteBack.Roots {
				if g.InstanceID == r.ID && g.RootID == id {
					granted = append([]string{}, g.Fields...)
					break
				}
			}
			cap.Enabled = policy.Enabled && len(granted) > 0
			// 禁用的来源也可预先绑定字段权限；重新启用后仍须通过本地读取器的实时授权。
			if _, ok := roots[id]; !ok && len(granted) > 0 {
				for _, plugin := range c.Plugins {
					if plugin.PluginID != r.Plugin.ID {
						continue
					}
					for _, instance := range plugin.Instances {
						if instance.InstanceID != r.ID {
							continue
						}
						for _, root := range instance.Config.MusicRoots {
							if root.ID != id {
								continue
							}
							b, err := config.BindDirectory(c.BindDirectoryInstance(plugin.PluginID, instance), root.Path)
							if err != nil || b.Location.Protocol != "file" {
								continue
							}
							if access, err := sourceaccess.New([]sourceaccess.RootConfig{{ID: id, Path: b.Path, Boundary: b.Boundary, Location: b.Location, Reader: b.Reader, Subdirectory: b.Subdirectory, OpenLocal: b.OpenLocal, OpenWritable: b.OpenWritable}}); err == nil {
								roots[id] = access.Roots()[0]
							}
						}
					}
				}
			}
			if root, ok := roots[id]; ok && (root.OpenLocal == nil || root.OpenWritable != nil) {
				grant := writeback.Root{Owner: r.Owner, InstanceID: r.ID, RootID: id, Path: root.Path, Identity: root.ExpectedIdentity, Fields: granted, OpenWritable: root.OpenWritable}
				if len(granted) > 0 {
					policy.Roots = append(policy.Roots, grant)
				}
				cap = rootWriteBackCapability(grant, cap.Enabled)
			}
			r.WriteBack[id] = cap
		}
	}
	return policy
}

func rootWriteBackCapability(grant writeback.Root, enabled bool) library.RootWriteBack {
	base := library.RootWriteBack{BoundPath: grant.Path, BoundIdentity: grant.Identity, Enabled: enabled,
		Fields: append([]string{}, grant.Fields...), Formats: []string{}}
	inspect := func() library.RootWriteBack {
		capability := base
		if actual, err := writeback.InspectCapability(grant, flac.New()); err == nil {
			capability.Available = actual.Available
			capability.Formats = actual.Formats
			capability.Replacement = actual.Replacement
		}
		return capability
	}
	if grant.OpenWritable == nil {
		return inspect()
	}
	scoped := base
	scoped.Inspect = inspect
	return scoped
}

func configureWriteBack(ctx context.Context, c config.Config, store storage.Backend, lib *library.Service, content *mediastore.ContentService, runtimes []library.Runtime, policy writeback.Policy, probe library.Probe, probeSessions ...library.ProbeSession) (*writebackhost.Service, func(), error) {
	journal, err := writeback.OpenJournal(filepath.Join(c.DataRoot, "writeback"))
	if err != nil {
		return nil, nil, err
	}
	settings := writebackhost.Config{Policy: policy, AllowOverwrite: c.WriteBack.AllowOverwrite, Probe: probe, TagFormat: flac.New()}
	if len(probeSessions) > 0 {
		settings.ProbeSession = probeSessions[0]
	}
	service, err := writebackhost.New(store, lib, content, journal, runtimes, settings)
	if err != nil {
		journal.Close()
		return nil, nil, err
	}
	return service, func() { service.Close(); journal.Close() }, nil
}
