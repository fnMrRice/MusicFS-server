package bootstrap

import (
	"context"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/metadata/enrichment"
	"github.com/fnMrRice/MusicFS-server/src/metadata/enrichmentworker"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

func registerScraperManagement(manager *plugincontrol.Manager, c config.Config, service *enrichmentworker.Service) error {
	for _, p := range c.Plugins {
		if registration, registered := enrichment.Lookup(p.PluginID); registered {
			for _, i := range p.Instances {
				id := i.InstanceID
				r, _ := service.Runtime(id)
				r.Gate = manager.Gate(id)
				if err := service.UpdateRuntime(r); err != nil {
					return err
				}
				hooks := plugincontrol.Hooks{
					Ready:        func() bool { r, _ := service.Runtime(id); return r.Host != nil },
					Capabilities: func() []string { r, _ := service.Runtime(id); return append([]string{}, r.Descriptor.Fields...) },
					PluginVersion: func() string {
						r, _ := service.Runtime(id)
						if r.Host == nil {
							return ""
						}
						return r.Host.PluginVersion()
					},
					Start: func(ctx context.Context, p config.Plugin, i config.Instance) error {
						if err := ctx.Err(); err != nil {
							return err
						}
						if err := requireBuiltinPlugin(p); err != nil {
							return err
						}
						host, err := registration.Open(enrichment.HostConfig{HostServices: pluginReads(c, p, i), Builtin: true, WorkDir: c.DataRoot, InstanceID: id, MaxConcurrent: 1})
						if err != nil {
							return err
						}
						return service.UpdateRuntime(enrichmentworker.Runtime{ID: id, Name: i.Name, Owner: domain.LibraryScope, Enabled: p.CanStart(i), Host: host, Gate: manager.Gate(id)})
					},
					Stop: func(ctx context.Context) error {
						gate := manager.Gate(id)
						for gate.Active() > 0 {
							timer := time.NewTimer(10 * time.Millisecond)
							select {
							case <-ctx.Done():
								timer.Stop()
								return ctx.Err()
							case <-timer.C:
							}
						}
						r, _ := service.Runtime(id)
						r.Host = nil
						r.Enabled = false
						return service.UpdateRuntime(r)
					},
				}
				if err := manager.Register(id, hooks, r.Host != nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
