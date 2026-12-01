package pluginhost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/directoryidentity"
	"github.com/fnMrRice/MusicFS-server/sdk/inprocess"
	"github.com/fnMrRice/MusicFS-server/sdk/plugindisplay"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginlog"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/logging"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionnet"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionruntime"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type Worker struct {
	runtime      pluginproto.Runtime
	config       Config
	Access       *sourceaccess.Access
	Manifest     pluginproto.Manifest
	identity     *pluginproto.PluginIdentity
	displayCount *plugindisplay.Count
	peer         *pluginproto.Peer
	network      *extensionnet.Broker
	cancel       context.CancelFunc
	done         chan struct{}
	privateDir   string
	state        *stateStore
	mu           sync.Mutex
	snapshots    map[string]entrySnapshot
	scanGrants   map[string]scanGrant
}

func Start(ctx context.Context, cfg Config) (worker *Worker, startErr error) {
	if cfg.PluginID == "" {
		cfg.PluginID = defaultDirectoryPlugin
	}
	ctx = pluginlog.Context(ctx, cfg.PluginID, cfg.InstanceID)
	finish := pluginlog.Operation(ctx, "worker.start")
	defer func() { finish(startErr) }()
	cfg.Artifact = slices.Clone(cfg.Artifact)
	cfg.Settings = slices.Clone(cfg.Settings)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	declaration, _ := pluginconfig.Lookup(cfg.PluginID)
	var rootIDs []string
	for _, root := range cfg.Roots {
		rootIDs = append(rootIDs, root.ID)
	}
	var resolved [][]string
	if cfg.Granted != nil {
		resolved = append(resolved, cfg.Granted)
	}
	rt, err := pluginservices.Resolve(declaration.Identity, rootIDs, cfg.Network, resolved...)
	if err != nil {
		return nil, err
	}
	builtin := declaration.Execution == "native" && !declaration.ExternalNative
	run := directoryRunner(cfg.PluginID)
	if builtin && run == nil {
		return nil, fmt.Errorf("UNSUPPORTED: builtin directory provider is not registered")
	}
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return nil, err
	}
	state := &stateStore{dir: filepath.Join(cfg.StateDir, "plugin-state")}
	previous, err := state.load("root-identities")
	if err != nil {
		return nil, err
	}
	var known map[string]string
	if len(previous.Value) > 0 {
		if err = json.Unmarshal(previous.Value, &known); err != nil {
			return nil, err
		}
	}
	for i := range cfg.Roots {
		if expected := known[cfg.Roots[i].ID]; expected != "" {
			cfg.Roots[i].ExpectedIdentity = expected
		}
	}
	access, err := sourceaccess.NewContext(ctx, cfg.Roots)
	if err != nil {
		return nil, err
	}
	identities := map[string]string{}
	for _, root := range access.Roots() {
		identities[root.ID] = root.ExpectedIdentity
	}
	b, _ := json.Marshal(identities)
	if _, err = state.save(pluginproto.StateRequest{Key: "root-identities", Revision: previous.Revision, Value: b}); err != nil {
		return nil, err
	}
	privateDir, err := os.MkdirTemp(cfg.StateDir, "worker-")
	if err != nil {
		return nil, err
	}
	workerCtx, cancel := context.WithCancel(ctx)
	broker, err := extensionnet.New(cfg.Network, cfg.PluginID)
	if err != nil {
		cancel()
		os.Remove(privateDir)
		return nil, err
	}
	w := &Worker{runtime: rt, config: cfg, network: broker, Access: access, cancel: cancel, done: make(chan struct{}), privateDir: privateDir, state: state, snapshots: map[string]entrySnapshot{}, scanGrants: map[string]scanGrant{}}
	w.config.Artifact = nil
	finishWorker := func() {
		cancel()
		broker.Close()
		w.peer.Close()
		w.peer.Wait()
		_ = os.Remove(privateDir)
		close(w.done)
	}
	workerStarted := false
	defer func() {
		if !workerStarted {
			cancel()
			broker.Close()
			_ = os.Remove(privateDir)
		}
	}()
	if builtin {
		local := inprocess.Start(workerCtx, run)
		w.peer = pluginproto.NewPluginHostPeer(workerCtx, local.Output, local.Input, w.handle)
		go func() {
			<-local.Done
			finishWorker()
		}()
	} else if declaration.Execution == "sandbox" {
		module, err := extensionruntime.Start(workerCtx, cfg.Artifact)
		if err != nil {
			return nil, err
		}
		w.peer = pluginproto.NewPluginHostPeer(workerCtx, module.Output, module.Input, w.handle)
		go func() { <-module.Done; finishWorker() }()
	} else {
		path, err := extensionruntime.NativeExecutable(privateDir, cfg.Artifact)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !workerStarted {
				_ = os.Remove(path)
			}
		}()
		cmd := exec.CommandContext(workerCtx, path, cfg.Args...)
		cmd.Dir = privateDir
		cmd.Env = []string{}
		for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP"} {
			if v := os.Getenv(key); v != "" {
				cmd.Env = append(cmd.Env, key+"="+v)
			}
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			os.Remove(privateDir)
			return nil, err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			os.Remove(privateDir)
			return nil, err
		}
		stderr := logging.PluginStderr(cfg.PluginID, cfg.InstanceID)
		cmd.Stderr = stderr
		defer func() {
			if cmd.Process == nil {
				_ = stderr.Close()
			}
		}()
		cmd.WaitDelay = 2 * time.Second
		if err = cmd.Start(); err != nil {
			cancel()
			os.Remove(privateDir)
			return nil, fmt.Errorf("UNSUPPORTED: worker failed to start")
		}
		w.peer = pluginproto.NewPluginHostPeer(workerCtx, stdout, stdin, w.handle)
		go func() {
			cmd.Wait()
			stderr.Close()
			_ = os.Remove(path)
			finishWorker()
		}()
	}
	workerStarted = true
	var random [24]byte
	rand.Read(random[:])
	nonce := hex.EncodeToString(random[:])
	handshake, cancelHandshake := context.WithTimeout(ctx, 5*time.Second)
	defer cancelHandshake()
	// 无响应的 Worker 可能阻塞在首帧写入；握手超时独立关闭其传输。
	stopHandshake := context.AfterFunc(handshake, cancel)
	var ready pluginproto.Ready
	err = w.peer.Call(handshake, "host.hello", pluginproto.Hello{ProtocolVersion: pluginproto.ProtocolVersion, InstanceID: cfg.InstanceID, Nonce: nonce, ConfigRevision: "1"}, &ready)
	defer stopHandshake()
	if err == nil {
		err = pluginconfig.ValidateManifest(ready.Manifest, "provider")
	}
	if err == nil && (ready.InstanceID != cfg.InstanceID || ready.Nonce != nonce || ready.Manifest.PluginID != cfg.PluginID) {
		err = fmt.Errorf("PROTOCOL_MISMATCH: invalid handshake")
	}
	if err == nil && (ready.Manifest.Plugin == nil || !slices.Contains(ready.Manifest.Plugin.Features, "music-source")) {
		err = fmt.Errorf("PROTOCOL_MISMATCH: music source declaration is required")
	}
	if err != nil {
		w.Close()
		return nil, err
	}
	if err = pluginservices.Activate(handshake, w.peer, ready.Manifest.Plugin, w.handle); err != nil {
		w.Close()
		return nil, err
	}
	w.Manifest = ready.Manifest
	w.state.mu.Lock()
	w.state.rebindEnabled = w.Supports(directoryidentity.Capability)
	w.state.declarationReady = true
	w.state.mu.Unlock()
	pluginlog.Logger(ctx).InfoContext(ctx, "Plugin worker ready", "execution", declaration.Execution, "event", "plugin.lifecycle.started")
	w.identity = ready.Manifest.Plugin.Clone()
	displayContext, cancelDisplay := context.WithTimeout(ctx, time.Second)
	_ = w.loadDisplayCount(displayContext)
	cancelDisplay()
	return w, nil
}

// PluginIdentity returns only the verified declaration cached at startup.
func (w *Worker) PluginIdentity() *pluginproto.PluginIdentity { return w.identity.Clone() }

func (w *Worker) Scan(ctx context.Context, r pluginproto.ScanRequest) (pluginproto.ScanPage, error) {
	if err := w.state.ready(); err != nil {
		return pluginproto.ScanPage{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	grant, err := w.authorizeScan(ctx, &r)
	if err != nil {
		return pluginproto.ScanPage{}, err
	}
	defer func() { w.mu.Lock(); delete(w.scanGrants, grant); w.mu.Unlock() }()
	var page pluginproto.ScanPage
	err = w.peer.Call(ctx, "provider.scan", r, &page)
	if err == nil && page.PlanDigest != r.PlanDigest {
		err = fmt.Errorf("PROTOCOL_MISMATCH: scan result belongs to another plan")
	}
	if err == nil {
		err = w.validateScanReceipt(grant, &page)
	}
	return page, err
}
func (w *Worker) Resolve(ctx context.Context, r pluginproto.ResolveRequest) (pluginproto.Resource, error) {
	if err := w.state.ready(); err != nil {
		return pluginproto.Resource{}, err
	}
	var result pluginproto.Resource
	err := w.peer.Call(ctx, "provider.resolve", r, &result)
	return result, err
}
func (w *Worker) Close() error {
	pluginlog.Logger(w.peerContext()).Debug("Plugin worker stopping", "event", "plugin.lifecycle.stopping")
	w.cancel()
	w.peer.Close()
	select {
	case <-w.done:
		return nil
	case <-time.After(3 * time.Second):
		return fmt.Errorf("worker did not stop within deadline")
	}
}

func (w *Worker) peerContext() context.Context {
	return pluginlog.Context(context.Background(), w.config.PluginID, w.config.InstanceID)
}
func (w *Worker) Done() <-chan struct{} { return w.done }

// Supports 只读取握手后验证过的能力，不根据插件名称推断。
func (w *Worker) Supports(capability string) bool {
	return w != nil && slices.Contains(w.Manifest.Capabilities, capability)
}
