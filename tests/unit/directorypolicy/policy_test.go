package directorypolicy_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const (
	reader  = "test.source.reader-replacement"
	archive = "test.source.archive-replacement"
)

// 两个来源拥有相同的身份能力和配置模式，仅可信装配声明的目录策略不同。
func directorySource(id string, policy pluginconfig.DirectoryPolicy) pluginconfig.Declaration {
	identity := testkit.NativeFixtureIdentity()
	identity.ID = id
	identity.Permission.Requires = append(identity.Permission.Requires, pluginproto.PermissionRequirement{Name: "resource.file.write"})
	return pluginconfig.Declaration{
		ID: id, Role: "provider", SourceType: pluginproto.SourceLocal, Version: "1.0.0", Execution: "native",
		Identity: identity, Configuration: pluginconfig.LocalFiles, Directories: policy,
	}
}

var register = sync.OnceValue(func() error {
	mixed := directorySource(reader, pluginconfig.ReaderDirectories)
	mixed.DefaultInstance = "mixed"
	if err := pluginconfig.Register(mixed); err != nil {
		return err
	}
	readonly := directorySource(archive, pluginconfig.ReadOnlyLocalDirectories)
	readonly.DefaultInstance, readonly.EnsureInstance = "archive", true
	return pluginconfig.Register(readonly)
})

func load(t *testing.T, extra string) (config.Config, error) {
	t.Helper()
	if err := register(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	roots := map[string]string{"shared": t.TempDir()}
	testkit.SetLocalMusicDirectories(t, filepath.Join(dir, "data"), roots, roots)
	raw := `configVersion: 1
allowLoopbackHttp: true
allowedOrigins: ['http://127.0.0.1:8080']
resourceLocations: [{id: shared, protocol: ftp, host: example.test, root: /shared}]
` + extra
	doc, err := config.ParseDocument(testkit.DeploymentFixture(t, []byte(raw), path), path,
		map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"})
	if err != nil {
		return config.Config{}, err
	}
	return doc.Config, nil
}

func TestReplacementDirectoryPolicies(t *testing.T) {
	for _, tc := range []struct {
		id, target string
		allowed    []string
		writable   bool
	}{
		{reader, "local://shared", []string{"local://shared", "resource://shared"}, true},
		{archive, "resource://shared", []string{"resource://shared"}, false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			c, err := load(t, sourceYAML(tc.id, tc.target, ""))
			if err != nil {
				t.Fatal(err)
			}
			p := c.Plugins[0]
			i := p.Instances[0]
			if !slices.Equal(config.AllowedDirectories(i), tc.allowed) {
				t.Fatalf("unexpected directory grants: %v", config.AllowedDirectories(i))
			}
			if !p.CanStart(i) {
				t.Fatalf("authorized source could not start: pending=%t permissions=%+v", i.PendingConfiguration, p.PermissionsResolved)
			}
			if slices.Contains(p.PermissionsResolved.Granted, "resource.file.write") != tc.writable {
				t.Fatalf("optional write permission ignored the directory policy: %+v", p.PermissionsResolved)
			}
			b, err := config.BindDirectory(i, tc.target)
			if err != nil || b.Location.Protocol != "file" || b.OpenLocal == nil || (b.OpenWritable != nil) != tc.writable {
				t.Fatalf("unexpected local binding: %+v %v", b, err)
			}
			if path, err := c.LocalResourcePath(tc.id, tc.target); err != nil || path != b.Path {
				t.Fatalf("maintenance path disagrees with source binding: %q %v", path, err)
			}
			remote, err := config.BindDirectory(i, "resource://shared")
			if err != nil || (remote.Location.Protocol == "ftp") != tc.writable {
				t.Fatalf("resource root used the wrong reader: %+v %v", remote, err)
			}
			c.WriteBack.Roots = []config.WriteBackRoot{{InstanceID: i.InstanceID, RootID: "root", Fields: []string{"lyrics"}}}
			if err := c.Validate(); tc.writable && err != nil || !tc.writable && (err == nil || !strings.Contains(err.Error(), "writeBack")) {
				t.Fatalf("write-back grant did not follow the source policy: %v", err)
			}
			// 直接构造额外文件授权，核对绕过 YAML 时文件服务仍按装配声明限制权限。
			c.PluginOptions = config.NewPluginOptionFiles(c)
			if err := c.PluginOptions.Register((local.Plugin{}).Identity()); err != nil {
				t.Fatal(err)
			}
			forged := i
			forged.FileAccess = config.FileAccess{ReadRoots: []string{"shared"}, WriteRoots: []string{"shared"}}
			service := c.Files(tc.id, forged)
			for _, writing := range []bool{false, true} {
				if _, err := service.Resolve(t.Context(), "shared", writing); (err == nil) != tc.writable {
					t.Fatalf("extra file grant ignored the directory policy, writing=%v: %v", writing, err)
				}
			}
			c.DisabledResourcePlugins = []string{local.PluginID}
			blocked := c.BindDirectoryInstance(tc.id, i)
			if _, err := config.BindDirectory(blocked, tc.target); err == nil {
				t.Fatal("source still had access to a disabled local reader")
			}
			permissions := config.ResolvePluginPermissions(c)[tc.id]
			if tc.id == reader && len(permissions.Missing) != 0 {
				t.Fatal("available remote readers were ignored")
			}
			if tc.id == archive {
				if len(permissions.Missing) != 2 {
					t.Fatalf("unrelated reader supplied the required permissions: %+v", permissions)
				}
				for _, m := range permissions.Missing {
					if !slices.Equal(m.Providers, []string{local.PluginID}) {
						t.Fatalf("unexpected permission providers: %+v", m)
					}
				}
			}
		})
	}
}

func sourceYAML(id, target, extra string) string {
	return fmt.Sprintf(`plugins:
  - pluginId: %s
    enabled: true
    instances:
      - instanceId: selection
        enabled: true
        importDefaults: {importLyrics: false}
        config:
          musicRoots: [{id: root, name: Music, path: '%s'}]
%s`, id, target, extra)
}

func TestDirectoryPoliciesFailClosed(t *testing.T) {
	for _, tc := range []struct{ id, target, override string }{
		{archive, "local://shared", ""},
		{archive, "./Music", ""},
		{reader, "./Music", ""},
		{reader, "local://shared", "permissions: {readDirectories: []}"},
		{archive, "resource://shared", "permissions: {readDirectories: []}"},
		{archive, "resource://shared", "fileAccess: {writeRoots: [shared]}"},
		{archive, "resource://shared", "fileAccess: {readRoots: [shared]}"},
		{archive, "resource://shared", "directories: 2"},
	} {
		if _, err := load(t, sourceYAML(tc.id, tc.target, "        "+tc.override+"\n")); err == nil {
			t.Fatalf("accepted invalid directory settings: %+v", tc)
		}
	}
	const unknown = "test.source.invalid"
	for _, mutate := range []func(*pluginconfig.Declaration){
		func(d *pluginconfig.Declaration) { d.Directories = pluginconfig.DirectoryPolicy(255) },
		func(d *pluginconfig.Declaration) { d.EnsureInstance = true },
		func(d *pluginconfig.Declaration) { d.DefaultInstance = "not a seed" },
		func(d *pluginconfig.Declaration) { d.BundledWasmSHA256 = func() string { return "" } },
		func(d *pluginconfig.Declaration) { d.SourceType = pluginproto.SourceNetwork },
		func(d *pluginconfig.Declaration) { d.Configuration = nil },
	} {
		d := directorySource(unknown, pluginconfig.ReaderDirectories)
		mutate(&d)
		if err := pluginconfig.Register(d); err == nil || pluginconfig.SupportsDirectories(unknown) {
			t.Fatalf("accepted an invalid directory declaration: %+v", d)
		}
	}
	c, err := load(t, sourceYAML(reader, "local://shared", ""))
	if err != nil {
		t.Fatal(err)
	}
	i := c.Plugins[0].Instances[0]
	dir := t.TempDir()
	i.Permissions = &config.Permissions{ReadDirectories: []string{dir}}
	i = c.BindDirectoryInstance(unknown, i)
	if len(config.AllowedDirectories(i)) != 0 {
		t.Fatal("unregistered plugin inherited a previous directory grant")
	}
	for _, path := range []string{dir, "local://shared", "resource://shared"} {
		if _, err := config.BindDirectory(i, path); err == nil {
			t.Fatal("unregistered plugin could open a directory")
		}
	}
}

func TestDefaultInstanceOrderAndIdentity(t *testing.T) {
	c, err := load(t, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, seed string }{
		{"musicfs.plugin.source.localfiles", "local"},
		{"musicfs.plugin.content.cd_album", "cdrip"},
		{"musicfs.plugin.decoder.ffmpeg", "audio-default"},
		{"musicfs.plugin.decoder.ncm", "ncm-default"},
		{"musicfs.scraper.local", "scraper-local"},
		{"musicfs.plugin.source.netease", "netease-public"},
		{"musicfs.plugin.source.qqmusic", "qq-public"},
		{"musicfs.plugin.source.applemusic", "apple-public"},
		{"musicfs.plugin.source.bilibili", "bilibili-public"},
		{reader, "mixed"}, {archive, "archive"},
	}
	if len(c.Plugins) != len(want) {
		t.Fatalf("unexpected plugin count: %d", len(c.Plugins))
	}
	for n, p := range c.Plugins {
		if p.PluginID != want[n].id || len(p.Instances) != 1 || p.Instances[0].InstanceID != instanceid.Canonical(want[n].seed) {
			t.Fatalf("default plugin order or identity changed at %d: %+v", n, p)
		}
	}
	const selected = `plugins:
  - pluginId: test.source.reader-replacement
    instances: [{instanceId: archive, config: {}}]
  - pluginId: test.source.archive-replacement
    enabled: false
    instances: []
`
	parsed, err := load(t, selected)
	if err != nil {
		t.Fatal(err)
	}
	direct := config.Config{Plugins: []config.Plugin{
		{PluginID: reader, Instances: []config.Instance{{InstanceID: instanceid.Canonical("archive")}}},
		{PluginID: archive},
	}}
	direct.NormalizeRuntime()
	direct.NormalizeRuntime()
	for _, c := range []config.Config{parsed, direct} {
		p := c.Plugins[1]
		if len(c.Plugins) != 3 || p.PluginID != archive || p.Enabled || len(p.Instances) != 1 || p.Instances[0].InstanceID != instanceid.Canonical("archive-builtin") {
			t.Fatalf("explicit selection, disable or occupied ID lost: %+v", p)
		}
	}
}
