package pluginhost_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"github.com/fnMrRice/MusicFS-server/tests/testkit/fileprobe"
	"go.yaml.in/yaml/v3"
)

func TestFileServiceAcrossSandbox(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settingsDir, libraryDir, admin := filepath.Join(root, "data"), filepath.Join(root, "library"), filepath.Join(root, "admin")
	for _, path := range []string{libraryDir, admin} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	c := config.Config{DataRoot: settingsDir, SourcePath: filepath.Join(admin, "server.yaml")}
	c.PluginOptions = config.NewPluginOptionFiles(c)
	if err := os.WriteFile(c.SourcePath, []byte("private deployment"), 0600); err != nil {
		t.Fatal(err)
	}
	identity := fileprobe.Identity()
	for _, p := range []*pluginproto.PluginIdentity{identity, (local.Plugin{}).Identity()} {
		if err := c.PluginOptions.Register(p); err != nil {
			t.Fatal(err)
		}
	}
	providerSettings := filepath.Join(settingsDir, "plugin-config", local.PluginID+".yaml")
	setRoots := func(read, write []pluginproto.DirectoryRoot) {
		t.Helper()
		doc, err := yaml.Marshal(map[string]any{"preference": map[string][]pluginproto.DirectoryRoot{"readRoots": read, "writeRoots": write}})
		if err == nil {
			err = os.WriteFile(providerSettings, doc, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	shared := pluginproto.DirectoryRoot{ID: "shared", Path: libraryDir}
	setRoots([]pluginproto.DirectoryRoot{shared, shared, {ID: "providerOnly", Path: libraryDir}},
		[]pluginproto.DirectoryRoot{shared, {ID: "danger", Path: settingsDir}, {ID: "admin", Path: admin}})
	if _, ok := pluginconfig.Lookup(fileprobe.ID); !ok {
		if err := pluginconfig.Register(pluginconfig.Declaration{ID: fileprobe.ID, Role: "provider", SourceType: "local", Version: "0.1.0", Directories: pluginconfig.InstanceDirectories, Execution: "sandbox", Identity: identity, Configuration: pluginconfig.LocalFiles}); err != nil {
			t.Fatal(err)
		}
	}
	module := filepath.Join(root, "probe.wasm")
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", module, "./tests/testapps/file-probe")
	cmd.Dir = testkit.RepositoryRoot()
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	artifact, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	instance := config.Instance{InstanceID: "3bdd4699-d687-43f4-a96f-1ff50d5b2cce", FileAccess: config.FileAccess{ReadRoots: []string{"shared", "instanceOnly", "shared"}, WriteRoots: []string{"shared", "danger", "admin"}}}
	workerConfig := pluginhost.Config{PluginID: fileprobe.ID, InstanceID: instance.InstanceID, UserID: "probe", Artifact: artifact, SHA256: fmt.Sprintf("%x", sha256.Sum256(artifact)), StateDir: filepath.Join(root, "state"), Files: c.Files(fileprobe.ID, instance), Granted: []string{"configuration.read", "resource.file.read", "resource.file.write", "resource.directory.list"}}
	w, err := pluginhost.Start(ctx, workerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	call := func(method string, q any) (json.RawMessage, error) {
		t.Helper()
		body, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		answer, err := w.Resolve(ctx, pluginproto.ResolveRequest{ExternalID: method, ExpectedVersion: string(body)})
		return json.RawMessage(answer.ResourceRef), err
	}
	checkDenied := func(method string, q any) {
		t.Helper()
		if _, err := call(method, q); pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
			t.Fatalf("expected denied %s: %v", method, err)
		}
	}
	target := pluginproto.FileRequest{RootID: "shared", Path: "track.txt"}
	write := func(target pluginproto.FileRequest) pluginproto.FileWriteRequest {
		return pluginproto.FileWriteRequest{FileRequest: target, Data: []byte("new content")}
	}
	if _, err := call("host.file.write", write(target)); err != nil {
		t.Fatal(err)
	}
	raw, err := call("host.file.read", target)
	var data pluginproto.FileData
	if err != nil || json.Unmarshal(raw, &data) != nil || string(data.Data) != "new content" {
		t.Fatalf("read %s: %v", raw, err)
	}
	if disk, err := os.ReadFile(filepath.Join(libraryDir, target.Path)); err != nil || string(disk) != "new content" {
		t.Fatal("unexpected file on disk", err)
	}
	raw, err = call("host.file.list", pluginproto.FileListRequest{FileRequest: pluginproto.FileRequest{RootID: "shared", Path: "."}, Limit: 10})
	var page pluginproto.FilePage
	if err != nil || json.Unmarshal(raw, &page) != nil || !slices.Contains(page.Names, "track.txt") {
		t.Fatalf("list %s: %v", raw, err)
	}
	raw, err = call("host.runtime.get", struct{}{})
	var rt pluginproto.Runtime
	if err != nil || json.Unmarshal(raw, &rt) != nil || !slices.Equal(rt.Permission["resource.file.read"].Scope, []string{"shared"}) || !slices.Equal(rt.Permission["configuration.read"].Scope, []string{"config"}) || !slices.Equal(rt.Permission["resource.file.write"].Scope, []string{"shared"}) || strings.Contains(string(raw), libraryDir) {
		t.Fatalf("runtime scope %s: %v", raw, err)
	}
	if _, err = call("host.file.read", pluginproto.FileRequest{RootID: "config", Path: fileprobe.ID + ".yaml"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []pluginproto.FileRequest{{RootID: "config", Path: local.PluginID + ".yaml"}, {RootID: "serverConfig", Path: "server.yaml"}, {RootID: "shared", Path: "../admin/server.yaml"}, {RootID: "instanceOnly", Path: target.Path}, {RootID: "providerOnly", Path: target.Path}} {
		checkDenied("host.file.read", q)
	}
	for _, q := range []pluginproto.FileRequest{{RootID: "config", Path: fileprobe.ID + ".yaml"}, {RootID: "danger", Path: "plugin-config/" + local.PluginID + ".yaml"}, {RootID: "admin", Path: "server.yaml"}} {
		checkDenied("host.file.write", write(q))
	}
	t.Run("size-and-link-boundaries", func(t *testing.T) {
		tooLarge := make([]byte, pluginproto.MaxFileBytes+1)
		large := pluginproto.FileRequest{RootID: "shared", Path: "oversized.txt"}
		if err := os.WriteFile(filepath.Join(libraryDir, large.Path), tooLarge, 0600); err != nil {
			t.Fatal(err)
		}
		checkDenied("host.file.read", large)
		checkDenied("host.file.write", pluginproto.FileWriteRequest{FileRequest: target, Data: tooLarge})
		if err := os.Symlink(admin, filepath.Join(libraryDir, "outside")); err != nil {
			t.Log("directory symlink unavailable on this host")
			return
		}
		escape := pluginproto.FileRequest{RootID: "shared", Path: "outside/server.yaml"}
		checkDenied("host.file.read", escape)
		checkDenied("host.file.write", write(escape))
	})
	native := c.Files(local.PluginID, config.Instance{})
	params := json.RawMessage(`{"rootId":"serverConfig","path":"server.yaml"}`)
	if _, err := native.Handle(ctx, "host.file.read", params); err != nil {
		t.Fatal("native config-directory read", err)
	}
	if _, err := native.Handle(ctx, "host.file.write", json.RawMessage(`{"rootId":"serverConfig","path":"server.yaml","data":"WA=="}`)); err == nil {
		t.Fatal("native wrote config directory")
	}
	disabled := c
	disabled.DisabledResourcePlugins = []string{local.PluginID}
	if _, err := disabled.Files(fileprobe.ID, instance).Handle(ctx, "host.file.read", json.RawMessage(`{"rootId":"shared","path":"track.txt"}`)); pluginproto.ErrorCode(err) != "ACCESS_DENIED" {
		t.Fatal("disabled provider allowed read", err)
	}
	other := config.Instance{InstanceID: "3bdd4699-d687-43f4-a96f-1ff50d5b2ccf", FileAccess: config.FileAccess{ReadRoots: []string{"providerOnly"}}}
	c.Plugins = []config.Plugin{{PluginID: fileprobe.ID, Instances: []config.Instance{instance, other}}}
	manager, err := plugincontrol.New(ctx, c, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	items, err := manager.Details(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var managed *plugincontrol.Plugin
	for n := range items.Items {
		if items.Items[n].Plugin.ID == fileprobe.ID {
			managed = &items.Items[n]
		}
	}
	if managed == nil || managed.Runtime == nil || len(managed.Runtime.Permission["resource.file.read"].Scope) != 0 || len(managed.Instances) != 2 {
		t.Fatal("expected distinct instance scopes", managed)
	}
	body, err := json.Marshal(managed)
	if err != nil {
		t.Fatal(err)
	}
	if err := testkit.ContractSchema(t, "http", "ManagedPlugin").Validate(testkit.DecodeJSON(t, body)); err != nil {
		t.Fatal("management contract", err)
	}
	for _, i := range managed.Instances {
		expected := "shared"
		if i.InstanceID == other.InstanceID {
			expected = "providerOnly"
		}
		if i.Runtime == nil || !slices.Equal(i.Runtime.Permission["resource.file.read"].Scope, []string{expected}) {
			t.Fatal("cross-instance scope leak", i)
		}
	}
	setRoots([]pluginproto.DirectoryRoot{shared, {ID: "shared", Path: admin}}, nil)
	checkDenied("host.file.read", target)
	setRoots(nil, nil)
	checkDenied("host.file.read", target)
	checkDenied("host.file.write", write(target))
}
