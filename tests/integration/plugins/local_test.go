package plugins_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginhost"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
)

func wave(t *testing.T, path string) {
	t.Helper()
	b := make([]byte, 44+4800*2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 48000)
	binary.LittleEndian.PutUint32(b[28:], 96000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(b)-44))
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRealWorkerScanRestartRenameResolveAndIsolation(t *testing.T) {
	root := t.TempDir()
	wave(t, filepath.Join(root, "中文.wav"))
	wave(t, filepath.Join(root, "copy.wav"))
	cfg := testkit.LocalFilesConfig(t, pluginhost.Config{InstanceID: "4bac928d-f959-5df3-9077-25730ec700e1", UserID: "owner", Roots: []sourceaccess.RootConfig{{ID: "music", Path: root}}, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w, err := pluginhost.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	identity := w.PluginIdentity()
	if identity == nil || identity.ID != "musicfs.plugin.source.localfiles" || identity.Name != "Local Music" ||
		identity.LocalizedNames["zh-Hans"] != "本地音乐" || !slices.Equal(identity.Types, []string{"music-source"}) ||
		!slices.Contains(identity.Features, "directory-source") || !slices.Contains(identity.Features, "reader-directories") {
		t.Fatal("local plugin did not declare its identity, music source type and directory feature", identity)
	}
	page, err := w.Scan(ctx, scopedRequest(w, pluginproto.ScanRequest{RootID: "music", ScanID: "s1", Generation: 1, Limit: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.NextCursor == "" || page.Complete {
		t.Fatalf("unexpected first page: %+v", page)
	}
	last, err := w.Scan(ctx, scopedRequest(w, pluginproto.ScanRequest{RootID: "music", ScanID: "s1", Generation: 1, Limit: 1, Cursor: page.NextCursor}))
	if err != nil {
		t.Fatal(err)
	}
	if !last.Complete || len(last.Items) != 1 || page.Items[0].ExternalID == last.Items[0].ExternalID {
		t.Fatalf("bad final page: %+v", last)
	}
	original := last.Items[0]
	resource, err := w.Resolve(ctx, pluginproto.ResolveRequest{ExternalID: original.ExternalID, ExpectedVersion: original.ObservedVersion})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Access.Open(ctx, sourceaccess.Scope{UserID: "other", InstanceID: "4bac928d-f959-5df3-9077-25730ec700e1", TaskID: "provider-resolve"}, resource.ResourceRef); err == nil {
		t.Fatal("cross-user resource accepted")
	}
	handle, err := w.Access.Open(ctx, sourceaccess.Scope{UserID: "owner", InstanceID: "4bac928d-f959-5df3-9077-25730ec700e1", TaskID: "provider-resolve"}, resource.ResourceRef)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = handle.Read(make([]byte, 44)); err != nil {
		t.Fatal("worker shutdown invalidated independent open source", err)
	}
	handle.Close()
	if err = os.Rename(filepath.Join(root, original.RelativePath), filepath.Join(root, "renamed.wav")); err != nil {
		t.Fatal(err)
	}
	w, err = pluginhost.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	again, err := w.Scan(ctx, scopedRequest(w, pluginproto.ScanRequest{RootID: "music", ScanID: "s2", Generation: 2, Limit: 200}))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range again.Items {
		if item.RelativePath == "renamed.wav" {
			found = item.ExternalID == original.ExternalID
		}
	}
	if !found {
		t.Fatal("restarted renamed source lost stable external ID")
	}
	if _, err = w.Resolve(ctx, pluginproto.ResolveRequest{ExternalID: original.ExternalID, ExpectedVersion: "wrong"}); err == nil {
		t.Fatal("wrong version accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err = w.Scan(canceled, scopedRequest(w, pluginproto.ScanRequest{RootID: "music", ScanID: "cancel", Generation: 3, Limit: 200})); err == nil {
		t.Fatal("canceled scan succeeded")
	}
}

func TestWorkerRegistryRejectsUntrustedBinary(t *testing.T) {
	cfg := pluginhost.Config{PluginID: "musicfs.plugin.source.localfiles", Artifact: []byte{0, 97, 115, 109, 1, 0, 0, 0}, SHA256: "wrong", InstanceID: "2ce25731-bf3a-5a9e-8e59-47b2221feeb0", UserID: "u", StateDir: t.TempDir()}
	if cfg.Validate() == nil {
		t.Fatal("wrong checksum accepted")
	}
	cfg.Disabled = true
	if cfg.Validate() == nil {
		t.Fatal("disabled worker accepted")
	}
}

func TestDirectoryExecutionIsFixedBeforeStartingCode(t *testing.T) {
	const local = "musicfs.plugin.source.localfiles"
	if err := pluginhost.RegisterBuiltin(local, func(context.Context, io.ReadCloser, io.WriteCloser) error { return nil }); err == nil {
		t.Fatal("sandboxed plugin accepted an in-process runner")
	}
	artifact := []byte("native fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(artifact))
	cfg := pluginhost.Config{PluginID: local, Artifact: artifact, SHA256: digest, InstanceID: "one", UserID: "user", StateDir: t.TempDir()}
	if cfg.Validate() == nil {
		t.Fatal("sandboxed plugin accepted native bytes")
	}
	approved := testkit.NativeFixtureApproval(t, digest)
	cfg.PluginID = testkit.NativeFixtureID
	if cfg.Validate() == nil {
		t.Fatal("native program accepted without deployment approval")
	}
	cfg.Unsandboxed = &config.NativeApproval{PluginID: local, SHA256: digest}
	if cfg.Validate() == nil {
		t.Fatal("native program accepted approval for another plugin")
	}
	cfg.Unsandboxed = approved
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Artifact = []byte("changed")
	if cfg.Validate() == nil {
		t.Fatal("replaced native program retained approval")
	}
}
