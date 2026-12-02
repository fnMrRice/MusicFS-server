package config_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	_ "github.com/fnMrRice/MusicFS-server/src/plugins/builtinplugins"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const (
	artifactReader = "example.graph.artifact"
	lastReader     = "example.graph.last"
	middleReader   = "example.graph.middle"
	firstReader    = "example.graph.first"
	spareReader    = "example.graph.spare"
	optionalReader = "example.graph.optional"
)

var registerGraph = sync.OnceValue(func() error {
	required := func(name string) pluginproto.PermissionRequirement {
		return pluginproto.PermissionRequirement{Name: name, Required: true}
	}
	declarations := []struct {
		id, offer string
		needs     []pluginproto.PermissionRequirement
	}{
		{firstReader, "", []pluginproto.PermissionRequirement{required("transformed")}},
		{middleReader, "transformed", []pluginproto.PermissionRequirement{required("sample*")}},
		{lastReader, "samples", nil}, {spareReader, "samples", nil},
		{optionalReader, "", []pluginproto.PermissionRequirement{{Name: "samples", Required: false}}},
	}
	for _, d := range declarations {
		p := pluginproto.PermissionDeclaration{Requires: d.needs}
		if d.offer != "" {
			p.Provides = []pluginproto.PermissionNode{{Name: d.offer}}
		}
		id := &pluginproto.PluginIdentity{ID: d.id, Name: "Graph test", Desc: "Permission graph fixture.", Execution: "native", Types: []string{"music-source"}, LocalizedNames: map[string]string{}, IdentityOptions: pluginproto.IdentityOptions{Permission: p}}
		if err := pluginconfig.Register(pluginconfig.Declaration{ID: d.id, Role: "provider", SourceType: pluginproto.SourceLocal, Execution: "native", Version: "1.0.0", Identity: id}); err != nil {
			return err
		}
	}
	identity := &pluginproto.PluginIdentity{ID: artifactReader, Name: "Graph module", LocalizedNames: map[string]string{}, Desc: "Externally installed test provider.", Execution: "sandbox", Types: []string{"music-source"}, IdentityOptions: pluginproto.IdentityOptions{Permission: pluginproto.PermissionDeclaration{Provides: []pluginproto.PermissionNode{{Name: "samples"}}}}}
	return pluginconfig.Register(pluginconfig.Declaration{ID: artifactReader, Role: "provider", SourceType: pluginproto.SourceLocal, Execution: "sandbox", Directories: true, Configuration: pluginconfig.LocalFiles, Version: "1.0.0", Identity: identity})
})

func TestPermissionCascadeSavesOneRevisionAndWaitsForRestart(t *testing.T) {
	if err := registerGraph(); err != nil {
		t.Fatal(err)
	}
	path, repo := prepare(t)
	raw := "configVersion: 1\nlisten: '127.0.0.1:8080'\nallowLoopbackHttp: true\nallowedOrigins: ['http://127.0.0.1:8080']\nplugins:\n"
	readers := []string{firstReader, middleReader, optionalReader, lastReader, spareReader}
	for _, id := range readers {
		raw += "  - pluginId: " + id + "\n    enabled: true\n    instances:\n      - instanceId: " + domain.NewID() + "\n        enabled: true\n        config: {}\n"
	}
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	store := open(t, path, repo)
	manager, err := plugincontrol.New(context.Background(), store.Current(), store, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	change := func(id string, enabled bool, key string) plugincontrol.Operation {
		t.Helper()
		op, err := manager.Change(context.Background(), "admin", config.Change{ExpectedRevision: store.Snapshot().Revision, IdempotencyKey: key, PluginID: id, Enabled: enabled})
		if err != nil {
			t.Fatal(err)
		}
		return op
	}
	if op := change(lastReader, false, "first-disable"); !op.RestartRequired || len(op.AffectedPlugins) > 0 {
		t.Fatalf("first provider: %+v", op)
	}
	if op := change(spareReader, false, "second-disable"); !slices.Equal(op.AffectedPlugins, []string{firstReader, middleReader}) {
		t.Fatalf("last provider: %+v", op)
	}
	for _, p := range manager.RuntimeConfig().Plugins {
		if slices.Contains(readers, p.PluginID) && (!p.Enabled || !p.CanStart(p.Instances[0])) {
			t.Fatalf("running plugin changed before restart: %s", p.PluginID)
		}
	}
	restarted := open(t, path, repo).Current()
	for _, p := range restarted.Plugins {
		if slices.Contains(readers, p.PluginID) && (p.PluginID == optionalReader) != p.Enabled {
			t.Fatalf("persisted enabled state for %s: %v", p.PluginID, p.Enabled)
		}
		if p.PluginID == middleReader {
			missing := p.PermissionsResolved.Missing
			if len(missing) != 1 || missing[0].Permission != "sample*" || !slices.Equal(missing[0].Providers, []string{lastReader, spareReader}) {
				t.Fatalf("missing permission details: %+v", missing)
			}
		}
	}
	change(lastReader, true, "enable-provider")
	if p := manager.Snapshot(); !p.RestartRequired {
		t.Fatal("request to enable a provider cleared pending consumer disables")
	}
}

func TestResourcePermissionProvidersUseStartupSwitches(t *testing.T) {
	cfg := config.Config{Plugins: []config.Plugin{{PluginID: "musicfs.plugin.source.localfiles", Enabled: true, Instances: []config.Instance{{Enabled: true}}}}}
	first := config.ResolvePluginPermissions(cfg)[cfg.Plugins[0].PluginID]
	if len(first.Missing) > 0 || !slices.Contains(first.Granted, "resource.directory.list") {
		t.Fatalf("installed resources: %+v", first)
	}
	cfg.DisabledResourcePlugins = []string{"musicfs.resource.local", "musicfs.resource.nas", "musicfs.resource.ftp", "musicfs.resource.webdav"}
	next := config.ResolvePluginPermissions(cfg)[cfg.Plugins[0].PluginID]
	if len(next.Missing) != 1 || next.Missing[0].Permission != "resource.directory.list" || !slices.Contains(next.Granted, "resource.file.read") {
		t.Fatalf("only HTTP reader: %+v", next)
	}
}

func TestCDRipRequiresLocalFileProvider(t *testing.T) {
	cfg := config.Config{Plugins: []config.Plugin{{PluginID: cdalbum.PluginID, Enabled: true}}}
	withLocal := config.ResolvePluginPermissions(cfg)[cdalbum.PluginID]
	if len(withLocal.Missing) != 0 || !slices.Contains(withLocal.Granted, "resource.file.read") ||
		!slices.Contains(withLocal.Granted, "resource.directory.list") || slices.Contains(withLocal.Granted, "resource.file.write") {
		t.Fatalf("unexpected CD access: %+v", withLocal)
	}
	cfg.DisabledResourcePlugins = []string{local.PluginID}
	withoutLocal := config.ResolvePluginPermissions(cfg)[cdalbum.PluginID]
	if len(withoutLocal.Missing) != 2 {
		t.Fatalf("CD read permissions supplied by another reader: %+v", withoutLocal)
	}
	for _, missing := range withoutLocal.Missing {
		if !slices.Contains([]string{"resource.file.read", "resource.directory.list"}, missing.Permission) ||
			!slices.Equal(missing.Providers, []string{local.PluginID}) || slices.Contains(withoutLocal.Granted, missing.Permission) {
			t.Fatalf("unexpected missing permission: %+v", missing)
		}
	}
}

func TestPermissionProviderRequiresInstalledVerifiedArtifact(t *testing.T) {
	if err := registerGraph(); err != nil {
		t.Fatal(err)
	}
	image, digest := testkit.LocalFilesArtifact(t)
	path := filepath.Join(t.TempDir(), "provider.wasm")
	enabled := []config.Instance{{Enabled: true}}
	cfg := config.Config{Plugins: []config.Plugin{{PluginID: middleReader, Enabled: true, Instances: enabled}, {PluginID: artifactReader, Enabled: true, Instances: enabled, Executable: path, SHA256: digest}}}
	check := func(want bool) {
		t.Helper()
		grants := config.ResolvePluginPermissions(cfg)[middleReader]
		if slices.Contains(grants.Granted, "samples") != want || (len(grants.Missing) == 0) != want {
			t.Fatalf("provider availability %v: %+v", want, grants)
		}
	}
	check(false)
	if err := os.WriteFile(path, image, 0600); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := os.WriteFile(path, []byte("changed artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	cfg.Plugins = cfg.Plugins[:1]
	check(false)
}

func TestResourceSwitchPersistsWithoutChangingCurrentRoutes(t *testing.T) {
	path, repo := prepare(t)
	root := t.TempDir()
	raw := configuration + "\nresourceLocations:\n  - {id: files, protocol: file, root: '" + root + "'}\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	store := open(t, path, repo)
	m, err := plugincontrol.New(context.Background(), store.Current(), store, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	op, err := m.Change(context.Background(), "admin", config.Change{ExpectedRevision: store.Snapshot().Revision, IdempotencyKey: "disable-local-reader", PluginID: "musicfs.resource.local", Enabled: false})
	if err != nil || !op.RestartRequired {
		t.Fatalf("save resource intent: %+v %v", op, err)
	}
	if !slices.Contains(op.AffectedPlugins, cdalbum.PluginID) {
		t.Fatalf("CD dependency was not included in the pending disable: %+v", op.AffectedPlugins)
	}
	current := m.RuntimeConfig().BindDirectoryInstance("musicfs.plugin.source.localfiles", config.Instance{})
	if _, err = config.BindDirectory(current, "resource://files"); err != nil {
		t.Fatalf("running route changed: %v", err)
	}
	restarted := open(t, path, repo)
	manager, err := plugincontrol.New(context.Background(), restarted.Current(), restarted, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if manager.Snapshot().RestartRequired {
		t.Fatal("restart did not apply the saved resource switch")
	}
	after := manager.RuntimeConfig()
	next := after.BindDirectoryInstance("musicfs.plugin.source.localfiles", config.Instance{})
	if _, err = config.BindDirectory(next, "resource://files"); err == nil {
		t.Fatal("disabled resource route survived restart")
	}
}
