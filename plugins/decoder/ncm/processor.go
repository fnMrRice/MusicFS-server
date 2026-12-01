package ncmdecoder

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/fnMrRice/MusicFS-server/sdk/inprocess"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginlog"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/logging"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginconfig"
)

type Config struct {
	HostServices                      pluginproto.Handler
	Builtin                           bool
	InstanceID                        string
	WorkerArgs                        []string
	WorkerPath, WorkerSHA256, WorkDir string
	MaxConcurrent                     int
}

type Processor struct {
	gate    atomic.Pointer[lifecycleBinding]
	version atomic.Pointer[string]
	config  Config
	slots   chan struct{}
}

type Decoded struct {
	reader   *channelReader
	artwork  *channelReader
	size     int64
	metadata Metadata
	cancel   context.CancelFunc
	closed   <-chan struct{}
}

func NewProcessor(cfg Config) (*Processor, error) {
	cfg.WorkerArgs = slices.Clone(cfg.WorkerArgs)
	if cfg.InstanceID == "" {
		cfg.InstanceID = uuid.NewString()
	}
	if !instanceid.Valid(cfg.InstanceID) {
		return nil, fmt.Errorf("invalid plugin instance UUID")
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 2
	}
	if cfg.MaxConcurrent < 1 || cfg.MaxConcurrent > 8 {
		return nil, fmt.Errorf("invalid NCM concurrency limit")
	}
	if cfg.WorkDir != "" {
		info, err := os.Stat(cfg.WorkDir)
		if !filepath.IsAbs(cfg.WorkDir) || err != nil || !info.IsDir() {
			return nil, fmt.Errorf("ACCESS_DENIED: invalid NCM worker directory")
		}
	}
	if err := verifyWorker(cfg); err != nil {
		return nil, err
	}
	return &Processor{config: cfg, slots: make(chan struct{}, cfg.MaxConcurrent)}, nil
}

func (p *Processor) Open(ctx context.Context, taskID, assetID string, input io.ReaderAt, size int64) (decoded *Decoded, openErr error) {
	ctx = pluginlog.Context(ctx, "musicfs.plugin.decoder.ncm", p.config.InstanceID)
	finish := pluginlog.Operation(ctx, "ncm.open")
	defer func() { finish(openErr) }()
	lease, err := p.AcquireLease(ctx)
	if err != nil {
		return nil, err
	}
	leaseTransferred := false
	defer func() {
		if !leaseTransferred {
			lease.Close()
		}
	}()
	if lease != nil {
		ctx = lease.Context()
	}
	if !validID(taskID) || len(taskID) > 196 || !validID(assetID) || input == nil || size <= 0 {
		return nil, fmt.Errorf("ACCESS_DENIED: invalid NCM task input")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case p.slots <- struct{}{}:
	default:
		return nil, fmt.Errorf("RATE_LIMITED: NCM decoding is busy")
	}
	release := true
	defer func() {
		if release {
			<-p.slots
		}
	}()
	if err := verifyWorker(p.config); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer func() {
		if release {
			cancel()
		}
	}()
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("TEMPORARY_FAILURE: NCM channel initialization failed")
	}
	nonce := hex.EncodeToString(random[:])
	channel, err := newDataChannel(ctx, nonce, "input", input, size)
	if err != nil {
		return nil, err
	}
	var peer *pluginproto.Peer
	processDone := make(chan struct{})
	if p.config.Builtin {
		local := inprocess.Start(ctx, RunWorker)
		peer = pluginproto.NewPluginHostPeer(ctx, local.Output, local.Input, p.config.HostServices)
		go func() { <-local.Done; cancel(); _ = peer.Close(); close(processDone) }()
	} else {
		cmd := exec.CommandContext(ctx, p.config.WorkerPath, p.config.WorkerArgs...)
		stderr := logging.PluginStderr("musicfs.plugin.decoder.ncm", p.config.InstanceID)
		cmd.Dir, cmd.Stderr, cmd.WaitDelay = p.config.WorkDir, stderr, time.Second
		defer func() {
			if cmd.Process == nil {
				_ = stderr.Close()
			}
		}()
		cmd.Env = []string{}
		for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP"} {
			if value := os.Getenv(key); value != "" {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			channel.Close()
			return nil, fmt.Errorf("TEMPORARY_FAILURE: NCM control channel unavailable")
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			channel.Close()
			return nil, fmt.Errorf("TEMPORARY_FAILURE: NCM control channel unavailable")
		}
		if err = cmd.Start(); err != nil {
			_ = stdin.Close()
			_ = stdout.Close()
			channel.Close()
			return nil, fmt.Errorf("UNSUPPORTED: NCM worker failed to start")
		}
		peer = pluginproto.NewPluginHostPeer(ctx, stdout, stdin, p.config.HostServices)
		go func() { _ = cmd.Wait(); _ = stderr.Close(); cancel(); _ = peer.Close(); close(processDone) }()
	}
	cleaned := make(chan struct{})
	var remote, artwork *channelReader
	// Cleanup ownership moves to this goroutine before any fallible RPC calls.
	release = false
	leaseTransferred = true
	readyToClean := make(chan struct{})
	go func() {
		defer lease.Close()
		<-ctx.Done()
		_ = peer.Close()
		channel.Close()
		<-readyToClean
		if remote != nil {
			remote.Close()
		}
		if artwork != nil {
			artwork.Close()
		}
		<-processDone
		<-p.slots
		close(cleaned)
	}()
	success := false
	defer func() {
		close(readyToClean)
		if !success {
			cancel()
			<-cleaned
		}
	}()
	startup, stopStartup := context.WithTimeout(ctx, 5*time.Second)
	defer stopStartup()
	var ready pluginproto.Ready
	hello := pluginproto.Hello{ProtocolVersion: pluginproto.ProtocolVersion, InstanceID: p.config.InstanceID, TaskID: taskID, Nonce: nonce, ConfigRevision: "1"}
	if err = peer.Call(startup, "host.hello", hello, &ready); err != nil {
		return nil, err
	}
	if pluginconfig.ValidateManifest(ready.Manifest, "audio") != nil || ready.Manifest.PluginID != "musicfs.plugin.decoder.ncm" || !slices.Contains(ready.Manifest.Capabilities, "audio.decrypt") || ready.Nonce != nonce || ready.InstanceID != hello.InstanceID {
		return nil, fmt.Errorf("PROTOCOL_MISMATCH: NCM worker identity mismatch")
	}
	if err = pluginservices.Activate(startup, peer, ready.Manifest.Plugin, p.config.HostServices); err != nil {
		return nil, err
	}
	version := ready.Manifest.PluginVersion
	p.version.Store(&version)
	var result openResult
	if err = peer.Call(startup, "ncm.open", openRequest{TaskID: taskID, AssetID: assetID, Nonce: nonce, InputURL: channel.url, Size: size}, &result); err != nil {
		return nil, err
	}
	validFormat := result.Metadata.Format == "mp3" && result.Metadata.MIME == "audio/mpeg" || result.Metadata.Format == "flac" && result.Metadata.MIME == "audio/flac"
	if result.TaskID != taskID || result.AssetID != assetID || result.Nonce != nonce || result.Size <= 0 || result.Size >= size || !validFormat {
		return nil, fmt.Errorf("PROTOCOL_MISMATCH: invalid NCM output descriptor")
	}
	remote, err = newChannelReader(ctx, result.OutputURL, nonce, "output", result.Size)
	if err != nil {
		return nil, err
	}
	if result.Artwork != nil {
		if result.Artwork.Size <= 0 || result.Artwork.Size > MaxCoverBytes || result.Artwork.Size > size-result.Size {
			return nil, fmt.Errorf("PROTOCOL_MISMATCH: invalid NCM artwork descriptor")
		}
		artwork, err = newChannelReader(ctx, result.Artwork.URL, nonce, "artwork", result.Artwork.Size)
		if err != nil {
			return nil, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	success = true
	pluginlog.Logger(ctx).DebugContext(ctx, "NCM stream opened", "inputBytes", size, "outputBytes", result.Size, "format", result.Metadata.Format)
	return &Decoded{reader: remote, artwork: artwork, size: result.Size, metadata: cloneMetadata(result.Metadata), cancel: cancel, closed: cleaned}, nil
}

// PluginVersion returns only a release verified by a completed worker handshake.
func (p *Processor) PluginVersion() string {
	if version := p.version.Load(); version != nil {
		return *version
	}
	return ""
}

func (d *Decoded) ReadAt(dst []byte, offset int64) (int, error) { return d.reader.ReadAt(dst, offset) }
func (d *Decoded) Size() int64                                  { return d.size }
func (d *Decoded) Metadata() Metadata                           { return cloneMetadata(d.metadata) }

// Artwork 的读取能力与解密音频共享任务生命周期，调用 Close 后不可继续读取。
func (d *Decoded) Artwork() (io.ReaderAt, int64) {
	if d.artwork == nil {
		return nil, 0
	}
	return d.artwork, d.artwork.size
}

func (d *Decoded) Close() error {
	d.cancel()
	<-d.closed
	return nil
}

func verifyWorker(cfg Config) error {
	if cfg.Builtin {
		return nil
	}
	if !filepath.IsAbs(cfg.WorkerPath) || len(cfg.WorkerSHA256) != 64 {
		return fmt.Errorf("ACCESS_DENIED: invalid NCM worker configuration")
	}
	f, err := os.Open(cfg.WorkerPath)
	if err != nil {
		return fmt.Errorf("ACCESS_DENIED: NCM worker unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("ACCESS_DENIED: invalid NCM worker file")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil || hex.EncodeToString(hash.Sum(nil)) != cfg.WorkerSHA256 {
		return fmt.Errorf("ACCESS_DENIED: NCM worker checksum mismatch")
	}
	return nil
}
