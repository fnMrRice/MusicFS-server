package config_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/bundledplugin"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func TestArtifactChecksRegisteredTypeAndPinnedBytes(t *testing.T) {
	dir := t.TempDir()
	data := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	path := filepath.Join(dir, "worker")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	local := config.Plugin{PluginID: "musicfs.plugin.source.localfiles", Executable: path, SHA256: digest}
	actual, err := local.LoadArtifact()
	if err != nil || string(actual) != string(data) || local.InProcess() {
		t.Fatal("implicit wasm artifact did not load", err)
	}
	previous := bundledplugin.LocalFilesWasmSHA256
	bundledplugin.LocalFilesWasmSHA256 = strings.Repeat("01", 32)
	_, err = local.LoadArtifact()
	bundledplugin.LocalFilesWasmSHA256 = previous
	if err == nil {
		t.Fatal("deployment replaced an embedded release digest")
	}
	approved := testkit.NativeFixtureApproval(t, strings.ToUpper(digest))
	ffmpeg := config.Plugin{PluginID: testkit.NativeFixtureID, Executable: path, SHA256: digest}
	if _, err := ffmpeg.LoadArtifact(); err == nil {
		t.Fatal("native artifact loaded without deployment approval")
	}
	ffmpeg.Unsandboxed = approved
	if _, err := ffmpeg.LoadArtifact(); err != nil {
		t.Fatal("approved native artifact rejected", err)
	}
	local.Unsandboxed = &config.NativeApproval{PluginID: local.PluginID, SHA256: digest}
	if _, err := local.LoadArtifact(); err == nil {
		t.Fatal("deployment approval created a missing plugin declaration")
	}
	ffmpeg.Unsandboxed.PluginID = local.PluginID
	if _, err := ffmpeg.LoadArtifact(); err == nil {
		t.Fatal("approval was transferred across plugin identities")
	}
	ffmpeg.Unsandboxed.PluginID = ffmpeg.PluginID
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte("changed"), path), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ffmpeg.LoadArtifact(); err == nil {
		t.Fatal("modified artifact executed under an old approval")
	}
	local.Unsandboxed = nil
	local.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
	if _, err := local.LoadArtifact(); err == nil {
		t.Fatal("native bytes accepted as a sandboxed module")
	}
	identity := pluginconfig.Identity("musicfs.plugin.content.cd_album")
	if identity.Desc == "" || len(identity.Types) < 2 {
		t.Fatal("missing static description or type declaration")
	}
}

func TestProcessAndUnsignedNativeCannotBeIntroducedOnReload(t *testing.T) {
	const id = "musicfs.plugin.decoder.ffmpeg"
	makeConfig := func(mode, extra string) string {
		settings := ""
		if mode != "" {
			settings = "    execution: " + mode + "\n"
		}
		return minimalYAML + "plugins:\n  - pluginId: " + id + "\n    instances: []\n" + settings + extra
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(makeConfig("", "")), path), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := config.OpenStore(ctx, path, map[string]string{"ACCESS_TOKEN": "test-credential-at-least-24-characters"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("ac", 32)
	fields := "    executable: 'worker'\n    sha256: " + hash + "\n"
	approval := "    unsandboxed: {pluginId: " + id + ", sha256: " + hash + "}\n"
	for _, raw := range []string{makeConfig("process", fields), makeConfig("sandbox", ""), makeConfig("native", ""), makeConfig("", fields+approval)} {
		if err := os.WriteFile(path, testkit.DeploymentFixture(t, []byte(raw), path), 0600); err != nil {
			t.Fatal(err)
		}
		if err := store.Reload(ctx); err == nil || !store.Current().Plugins[0].InProcess() {
			t.Fatal("hot reload introduced an external execution grant")
		}
	}
}
