package pluginhost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fnMrRice/MusicFS-server/plugins/source/online"
	"github.com/fnMrRice/MusicFS-server/sdk/inprocess"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginlog"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	coreconfig "github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/core/logging"
	"github.com/fnMrRice/MusicFS-server/src/plugins/accountstore"
	"github.com/fnMrRice/MusicFS-server/src/plugins/extensionruntime"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

type OnlineConfig struct {
	HTTPFilesDisabled                              bool
	Transport                                      http.RoundTripper
	ApprovedWorker                                 []byte
	HostServices                                   pluginproto.Handler
	Unsandboxed                                    *coreconfig.NativeApproval
	Args                                           []string
	SHA256, StateDir, Platform, UserID, InstanceID string
	Disabled                                       bool
	Timeout                                        time.Duration
}

type OnlineWorker struct {
	audioGrants    sync.Map
	accountMu      sync.Mutex
	restorePending atomic.Bool
	accountDisplay accountDisplaySnapshot
	accountStore   *accountstore.Store
	config         OnlineConfig
	peer           *pluginproto.Peer
	cancel         context.CancelFunc
	done           chan struct{}
	manifest       pluginproto.Manifest
	descriptor     pluginproto.OnlineDescriptor
	version        string
}

func StartOnline(parent context.Context, config OnlineConfig) (worker *OnlineWorker, startErr error) {
	parent = pluginlog.Context(parent, pluginproto.OnlinePluginID(config.Platform), config.InstanceID)
	finish := pluginlog.Operation(parent, "worker.start")
	defer func() { finish(startErr) }()
	config.Args = slices.Clone(config.Args)
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if config.Timeout == 0 {
		config.Timeout = 10 * time.Second
	}
	if pluginproto.OnlinePluginID(config.Platform) == "" || !pluginproto.OnlineIdentity(config.UserID) || !pluginproto.OnlineIdentity(config.InstanceID) || config.Timeout < time.Second || config.Timeout > 30*time.Second {
		return nil, domain.Fail("INVALID_ARGUMENT", "Invalid online worker configuration")
	}
	if config.Disabled || !filepath.IsAbs(config.StateDir) {
		return nil, domain.Fail("ACCESS_DENIED", "Invalid online worker state")
	}
	declaration, ok := pluginconfig.Lookup(pluginproto.OnlinePluginID(config.Platform))
	if !ok || declaration.Platform != config.Platform || declaration.Execution != "native" {
		return nil, domain.Fail("ACCESS_DENIED", "Online plugin has no registered native implementation")
	}
	if !declaration.ExternalNative && (len(config.ApprovedWorker) != 0 || config.SHA256 != "" || len(config.Args) != 0 || config.Unsandboxed != nil) {
		return nil, domain.Fail("ACCESS_DENIED", "Builtin online plugins reject external artifacts and arguments")
	}
	if declaration.ExternalNative {
		if config.Unsandboxed == nil || config.Unsandboxed.PluginID != declaration.ID || !strings.EqualFold(config.Unsandboxed.SHA256, config.SHA256) {
			return nil, domain.Fail("ACCESS_DENIED", "External online plugin approval does not match this identity and digest")
		}
		if len(config.ApprovedWorker) == 0 || len(config.ApprovedWorker) > 128<<20 {
			return nil, domain.Fail("ACCESS_DENIED", "Explicit approval for the native online worker is required")
		}
		config.ApprovedWorker = slices.Clone(config.ApprovedWorker)
		digest := sha256.Sum256(config.ApprovedWorker)
		if !strings.EqualFold(hex.EncodeToString(digest[:]), config.SHA256) {
			return nil, domain.Fail("ACCESS_DENIED", "Approved online worker digest differs")
		}
	}
	if err := os.MkdirAll(config.StateDir, 0700); err != nil {
		return nil, domain.Fail("TEMPORARY_FAILURE", "Online worker directory is unavailable")
	}
	privateDir, err := os.MkdirTemp(config.StateDir, "online-")
	if err != nil {
		return nil, domain.Fail("TEMPORARY_FAILURE", "Cannot create online worker directory")
	}
	cleanup := true
	var privateImage string
	removeWorker := func() {
		if privateImage != "" {
			_ = os.Remove(privateImage)
		}
		_ = os.Remove(privateDir)
	}
	defer func() {
		if cleanup {
			removeWorker()
		}
	}()
	ctx, cancel := context.WithCancel(parent)
	w := &OnlineWorker{config: config, cancel: cancel, done: make(chan struct{})}
	// 插件进程退出时，其账号代次授权的缓存读取也必须结束。
	context.AfterFunc(ctx, w.accountDisplay.invalidate)
	if !declaration.ExternalNative {
		local := inprocess.Start(ctx, func(ctx context.Context, input io.ReadCloser, output io.WriteCloser) error {
			return onlineplugins.Serve(ctx, config.Platform, input, output, config.Transport)
		})
		w.peer = pluginproto.NewPluginHostPeer(ctx, local.Output, local.Input, w.authorizeResource)
		go func() { <-w.peer.Done(); cancel() }()
		go func() {
			<-local.Done
			cancel()
			_ = w.peer.Close()
			removeWorker()
			close(w.done)
		}()
	} else {
		privateImage, err = extensionruntime.NativeExecutable(privateDir, config.ApprovedWorker)
		if err != nil {
			cancel()
			return nil, err
		}
		w.config.ApprovedWorker = nil
		cmd := exec.CommandContext(ctx, privateImage, config.Args...)
		onlineConfigureProcess(cmd)
		stderr := logging.PluginStderr(pluginproto.OnlinePluginID(config.Platform), config.InstanceID)
		cmd.Dir, cmd.Stderr, cmd.WaitDelay = privateDir, stderr, time.Second
		defer func() {
			if cmd.Process == nil {
				_ = stderr.Close()
			}
		}()
		cmd.Env = []string{}
		for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP"} {
			if v := os.Getenv(key); v != "" {
				cmd.Env = append(cmd.Env, key+"="+v)
			}
		}
		// 环境授权来自受信任插件装配；Worker 描述符不能申请其它宿主环境变量。
		for _, key := range onlineplugins.Plugin(config.Platform, onlineplugins.Options{}).Environment {
			if value := os.Getenv(key); value != "" {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			return nil, domain.Fail("TEMPORARY_FAILURE", "Online control channel is unavailable")
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			stdin.Close()
			return nil, domain.Fail("TEMPORARY_FAILURE", "Online control channel is unavailable")
		}
		if err = cmd.Start(); err != nil {
			cancel()
			stdin.Close()
			stdout.Close()
			return nil, domain.Fail("SOURCE_OFFLINE", "Online worker failed to start")
		}
		contain, err := onlineContainProcess(cmd.Process.Pid)
		if err != nil {
			cancel()
			stdin.Close()
			stdout.Close()
			cmd.Process.Kill()
			cmd.Wait()
			stderr.Close()
			return nil, domain.Fail("UNSUPPORTED", "Online process containment is unavailable")
		}
		w.peer = pluginproto.NewPluginHostPeer(ctx, stdout, stdin, w.authorizeResource)
		go func() { <-w.peer.Done(); cancel() }()
		go func() {
			_ = cmd.Wait()
			_ = stderr.Close()
			cancel()
			_ = w.peer.Close()
			contain()
			removeWorker()
			close(w.done)
		}()
	}
	cleanup = false
	failed := true
	defer func() {
		if failed {
			w.Close()
		}
	}()
	nonce, err := onlineRandom()
	if err != nil {
		return nil, err
	}
	hello := pluginproto.OnlineHello{Hello: pluginproto.Hello{ProtocolVersion: pluginproto.ProtocolVersion, InstanceID: config.InstanceID, Nonce: nonce, ConfigRevision: pluginproto.OnlineRevision}, UserID: config.UserID, TimeoutMs: config.Timeout.Milliseconds()}
	startup, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	var raw json.RawMessage
	if err = w.peer.Call(startup, "host.hello", hello, &raw); err != nil {
		return nil, onlineError(startup, err)
	}
	var ready pluginproto.Ready
	if pluginproto.DecodeOnline(raw, &ready) != nil || ready.Nonce != nonce || ready.InstanceID != config.InstanceID || pluginconfig.ValidateManifest(ready.Manifest, pluginproto.OnlinePluginID(config.Platform), "provider") != nil || pluginproto.ValidateOnlineManifest(ready.Manifest, config.Platform) != nil || !slices.Contains(ready.Manifest.Systems, runtime.GOOS) || !slices.Contains(ready.Manifest.Architectures, runtime.GOARCH) {
		return nil, domain.Fail("PROTOCOL_MISMATCH", "Online worker handshake mismatch")
	}
	if err = pluginservices.Activate(startup, w.peer, ready.Manifest.Plugin, config.HostServices); err != nil {
		return nil, err
	}
	w.manifest = ready.Manifest
	w.descriptor, err = w.Describe(startup)
	if err != nil {
		return nil, err
	}
	if err = pluginproto.ValidateOnlineDescriptor(ready.Manifest, w.descriptor, config.Platform); err != nil {
		return nil, domain.Fail("PROTOCOL_MISMATCH", "Online plugin descriptor does not match the handshake")
	}
	w.descriptor.Resources = w.descriptor.Resources.BindPlatform(config.Platform)
	w.version = ready.Manifest.PluginVersion
	if err = w.initializeAccount(startup); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	failed = false
	pluginlog.Logger(parent).InfoContext(parent, "Plugin worker ready", "builtin", !declaration.ExternalNative, "event", "plugin.lifecycle.started")
	return w, nil
}

func onlineRandom() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", domain.Fail("TEMPORARY_FAILURE", "Cannot initialize online request identity")
	}
	return hex.EncodeToString(b[:]), nil
}

func (w *OnlineWorker) Close() error {
	pluginlog.Logger(pluginlog.Context(context.Background(), pluginproto.OnlinePluginID(w.config.Platform), w.config.InstanceID)).Debug("Plugin worker stopping", "event", "plugin.lifecycle.stopping")
	w.cancel()
	_ = w.peer.Close()
	select {
	case <-w.done:
		return nil
	case <-time.After(3 * time.Second):
		return domain.Fail("TEMPORARY_FAILURE", "Online worker did not stop within deadline")
	}
}
func (w *OnlineWorker) Done() <-chan struct{} { return w.done }
func (w *OnlineWorker) Descriptor() pluginproto.OnlineDescriptor {
	return w.descriptor.Clone()
}

func (w *OnlineWorker) PluginIdentity() *pluginproto.PluginIdentity {
	return w.descriptor.Plugin.Clone()
}

func (w *OnlineWorker) PluginVersion() string { return w.version }

// Keep paths private; only identity and verified capabilities are public.
func (w *OnlineWorker) Platform() string { return w.config.Platform }
