package config_test

import (
	"context"
	"fmt"
	"go.yaml.in/yaml/v3"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library/musicdirs"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

const fixtureDirectorySource = "test.source.directory-defaults"

// 通用目录来源可显式配置实例授权。内置 CD 和本地音乐各有独立的根来源。
var registerDirectoryFixture = sync.OnceValue(func() error {
	identity := testkit.NativeFixtureIdentity()
	identity.ID = fixtureDirectorySource
	return pluginconfig.Register(pluginconfig.Declaration{
		ID: identity.ID, Identity: identity, Role: "provider", Version: "1.0.0", Execution: "native",
		SourceType: pluginproto.SourceLocal, Directories: pluginconfig.InstanceDirectories, Configuration: pluginconfig.LocalFiles,
	})
})

func directoryDocument(t *testing.T, pluginID, permissions string) (*config.Document, map[string]string) {
	t.Helper()
	if pluginID == fixtureDirectorySource {
		if err := registerDirectoryFixture(); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "server.yaml")
	// 仅启用被测目录来源，使启动时的默认目录发现与其他插件隔离。
	raw := `configVersion: 1
allowLoopbackHttp: true
allowedOrigins: ['http://127.0.0.1:8080']
plugins:
  - pluginId: ` + pluginID + `
    enabled: true
    instances:
      - instanceId: local
        enabled: true
        config: {}
` + permissions
	if pluginID == "musicfs.plugin.source.localfiles" {
		module, digest := testkit.InstallLocalFilesArtifact(t)
		raw = strings.Replace(raw, "    enabled: true", fmt.Sprintf("    executable: %q\n    sha256: %s\n    enabled: true", filepath.ToSlash(module), digest), 1)
	}
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(raw), path), 0600); err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}
	doc, err := config.ReadDocument(path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	return doc, overrides
}

func TestDefaultMusicPermissionDoesNotCreateStateOrSelectRoots(t *testing.T) {
	doc, _ := directoryDocument(t, fixtureDirectorySource, "")
	i := doc.Config.Plugins[0].Instances[0]
	if got := config.AllowedDirectories(i); !reflect.DeepEqual(got, []string{musicdirs.Default()}) {
		t.Fatalf("unexpected default permissions: %v", got)
	}
	if len(i.Config.MusicRoots) != 0 || !i.PendingConfiguration {
		t.Fatal("default permissions selected music roots")
	}
	if _, err := os.Stat(config.PluginDatabasePath(doc.Config)); !os.IsNotExist(err) {
		t.Fatalf("configuration read created persistent state: %v", err)
	}
	if _, err := os.Stat(musicdirs.Default()); !os.IsNotExist(err) {
		t.Fatalf("configuration read created a music directory: %v", err)
	}
}

func TestDirectoryDiscoveryPersistsOnceIncludingEmptyResults(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "found", true: "empty"}[empty], func(t *testing.T) {
			doc, overrides := directoryDocument(t, fixtureDirectorySource, "")
			music := filepath.Join(t.TempDir(), "NeteaseMusic")
			calls := 0
			c, err := config.InitializeLocalDirectories(context.Background(), doc.Config, func() []string {
				calls++
				if empty {
					return nil
				}
				return []string{music, music, doc.Config.DataRoot, filepath.Join(doc.Config.CacheRoot, "Music")}
			})
			if err != nil {
				t.Fatal(err)
			}
			want := []string{musicdirs.Default()}
			if !empty {
				want = append(want, music)
			}
			if got := config.AllowedDirectories(c.Plugins[0].Instances[0]); !reflect.DeepEqual(got, want) {
				t.Fatalf("unexpected initialized permissions: %v", got)
			}
			restarted, err := config.ReadDocument(doc.Path, overrides)
			if err != nil {
				t.Fatal(err)
			}
			if got := config.AllowedDirectories(restarted.Config.Plugins[0].Instances[0]); !reflect.DeepEqual(got, want) {
				t.Fatalf("restart lost permissions: %v", got)
			}
			if restarted.Revision == doc.Revision {
				t.Fatal("discovery state did not participate in configuration revision")
			}
			_, err = config.InitializeLocalDirectories(context.Background(), restarted.Config, func() []string {
				calls++
				return []string{filepath.Join(t.TempDir(), "new-Music")}
			})
			if err != nil || calls != 1 {
				t.Fatalf("discovery repeated: calls=%d err=%v", calls, err)
			}
			again, err := config.ReadDocument(doc.Path, overrides)
			if err != nil || again.Revision != restarted.Revision {
				t.Fatalf("restart changed the saved revision: %v", err)
			}
			raw, err := os.ReadFile(doc.Path)
			if err != nil || string(raw) != string(doc.Raw) {
				t.Fatalf("discovery rewrote deployment YAML: %v", err)
			}
		})
	}
}

func TestExplicitDirectoryPermissionsOverrideDefaultsAndDisableDiscovery(t *testing.T) {
	for _, permissions := range []string{"[]", "['./manual']"} {
		t.Run(permissions, func(t *testing.T) {
			doc, _ := directoryDocument(t, fixtureDirectorySource, "        permissions:\n          readDirectories: "+permissions+"\n")
			before := config.AllowedDirectories(doc.Config.Plugins[0].Instances[0])
			c, err := config.InitializeLocalDirectories(context.Background(), doc.Config, func() []string {
				t.Fatal("explicit permissions triggered discovery")
				return nil
			})
			if err != nil || !reflect.DeepEqual(config.AllowedDirectories(c.Plugins[0].Instances[0]), before) {
				t.Fatalf("explicit permissions changed: %v", err)
			}
			if _, err := os.Stat(config.PluginDatabasePath(c)); !os.IsNotExist(err) {
				t.Fatalf("explicit permissions created discovery state: %v", err)
			}
		})
	}
}

func TestSavedDefaultPermissionsDoNotOverrideRevocationOrEmptySettings(t *testing.T) {
	doc, overrides := directoryDocument(t, fixtureDirectorySource, "")
	music := filepath.Join(t.TempDir(), "Music")
	if _, err := config.InitializeLocalDirectories(context.Background(), doc.Config, func() []string { return []string{music} }); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(doc.Config.DataRoot, "plugin-config", fixtureDirectorySource+".yaml")
	raw, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string][]map[string]any
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["instances"][0]["name"] = "Saved empty selection"
	raw, err = yaml.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restarted, err := config.ReadDocument(doc.Path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	i := restarted.Config.Plugins[0].Instances[0]
	if len(i.Config.MusicRoots) != 0 || !i.PendingConfiguration || i.Name != "Saved empty selection" {
		t.Fatal("default discovery replaced saved settings")
	}
	fields["instances"][0]["permissions"] = map[string]any{"readDirectories": []string{}}
	revoked, err := yaml.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, revoked, 0600); err != nil {
		t.Fatal(err)
	}
	restarted, err = config.ReadDocument(doc.Path, overrides)
	if err != nil || len(config.AllowedDirectories(restarted.Config.Plugins[0].Instances[0])) != 0 {
		t.Fatalf("saved discovery bypassed revocation: %v", err)
	}
}

func TestSelectedDirectoryDoesNotExtendDefaultPermissions(t *testing.T) {
	doc, overrides := directoryDocument(t, fixtureDirectorySource, "")
	sidecar := filepath.Join(doc.Config.DataRoot, "plugin-config", fixtureDirectorySource+".yaml")
	raw, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), "config: {}", "config: {musicRoots: [{id: chosen, name: Selected, path: './outside'}]}", 1))
	if err = os.WriteFile(sidecar, raw, 0600); err != nil {
		t.Fatal(err)
	}
	parsed, err := config.ReadDocument(doc.Path, overrides)
	if err != nil {
		t.Fatal(err)
	}
	i := parsed.Config.Plugins[0].Instances[0]
	if !reflect.DeepEqual(config.AllowedDirectories(i), []string{musicdirs.Default()}) || len(i.Config.MusicRoots) != 1 || !i.PendingConfiguration {
		t.Fatalf("directory selection extended default permissions: %+v", i)
	}
	if _, err := config.BindDirectory(i, i.Config.MusicRoots[0].Path); err == nil {
		t.Fatal("selected directory granted itself access")
	}
	source := config.Instance{Config: i.Config}
	if len(config.AllowedDirectories(source)) != 0 {
		t.Fatal("an instance without directory permissions inherited its selection")
	}
	if _, err := config.BindDirectory(source, source.Config.MusicRoots[0].Path); err == nil {
		t.Fatal("a selection without directory permissions opened a directory")
	}
}

func TestDisabledLocalInstancesDoNotDiscoverDirectories(t *testing.T) {
	for _, disablePlugin := range []bool{false, true} {
		t.Run(map[bool]string{false: "instance", true: "plugin"}[disablePlugin], func(t *testing.T) {
			doc, _ := directoryDocument(t, fixtureDirectorySource, "")
			if disablePlugin {
				doc.Config.Plugins[0].Enabled = false
			} else {
				doc.Config.Plugins[0].Instances[0].Enabled = false
			}
			_, err := config.InitializeLocalDirectories(context.Background(), doc.Config, func() []string {
				t.Fatal("disabled instance triggered discovery")
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(config.PluginDatabasePath(doc.Config)); !os.IsNotExist(err) {
				t.Fatalf("disabled instance created discovery state: %v", err)
			}
		})
	}
}
