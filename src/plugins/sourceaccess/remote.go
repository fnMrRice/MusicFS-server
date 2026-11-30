package sourceaccess

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/fnMrRice/MusicFS-server/sdk/audioformat"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

// 远端顺序流生成受限的本机快照，让探测和播放可以独立定位到同一份字节。
const maxRemoteFileBytes = 1 << 30

var remoteSnapshots = make(chan struct{}, 4)

func (cfg RootConfig) Remote() bool {
	return cfg.Location.Protocol != "" && cfg.Location.Protocol != "file"
}

func openRemoteRoot(ctx context.Context, cfg RootConfig) (resource.Root, string, error) {
	if cfg.Reader == nil || !resource.ValidPath(cfg.Subdirectory) {
		return nil, "", fmt.Errorf("ACCESS_DENIED: invalid resource root")
	}
	root, err := cfg.Reader.OpenRoot(ctx, cfg.Location, cfg.Subdirectory)
	if err != nil {
		return nil, "", err
	}
	identified, ok := root.(resource.IdentifiedRoot)
	if !ok || identified.Identity() == "" {
		root.Close()
		return nil, "", fmt.Errorf("SOURCE_OFFLINE: resource root identity is unavailable")
	}
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s",
		cfg.Location.ID, cfg.Location.Protocol, cfg.Location.Host, cfg.Location.Port, cfg.Location.Root, cfg.Subdirectory, identified.Identity())
	identity := hex.EncodeToString(digest.Sum(nil))
	if cfg.ExpectedIdentity != "" && cfg.ExpectedIdentity != identity {
		root.Close()
		return nil, "", fmt.Errorf("RESOURCE_CHANGED: resource root identity changed")
	}
	return root, identity, nil
}

func (a *Access) inspectRemote(ctx context.Context, cfg RootConfig, name, version string) (pluginproto.Entry, error) {
	root, _, err := openRemoteRoot(ctx, cfg)
	if err != nil {
		return pluginproto.Entry{}, err
	}
	defer root.Close()
	return a.readRemote(ctx, root, cfg, name, version, nil)
}

// readRemote 在一次顺序读取中识别格式、计算内容版本并按需保存快照。
// 读前与读后的属性必须一致。后续消费已索引文件还须匹配完整字节摘要。
func (a *Access) readRemote(ctx context.Context, root fs.FS, cfg RootConfig, name, expected string, snapshot io.Writer) (pluginproto.Entry, error) {
	var entry pluginproto.Entry
	if name == "." || !resource.ValidPath(name) {
		return entry, fmt.Errorf("ACCESS_DENIED: invalid resource path")
	}
	if err := ctx.Err(); err != nil {
		return entry, err
	}
	f, err := root.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return entry, fmt.Errorf("NOT_FOUND: resource file is unavailable")
		}
		return entry, err
	}
	defer f.Close()
	return a.readRemoteFile(ctx, f, cfg, name, expected, snapshot, nil)
}

// 包内未识别为音频的文件使用同一次顺序读取的头部区分图片、文本和其他附件。
type remoteFileProbe struct {
	header []byte
	audio  bool
}

func remoteObjectID(info fs.FileInfo) string {
	if identified, ok := info.(interface{ FileIdentity() string }); ok {
		return identified.FileIdentity()
	}
	return ""
}

func (a *Access) readRemoteFile(ctx context.Context, f fs.File, cfg RootConfig, name, expected string, snapshot io.Writer, probe *remoteFileProbe) (pluginproto.Entry, error) {
	var entry pluginproto.Entry
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return entry, fmt.Errorf("SOURCE_OFFLINE: resource file is unavailable")
	}
	if before.Size() < -1 || before.Size() > maxRemoteFileBytes {
		return entry, fmt.Errorf("RATE_LIMITED: resource file exceeds the read limit")
	}
	hash := sha256.New()
	var out io.Writer = hash
	if snapshot != nil {
		out = io.MultiWriter(hash, snapshot)
	}
	// HTTP 响应可省略长度。按同一个上限读取，发布实际收到的字节数。
	limit := before.Size()
	if limit == -1 {
		limit = maxRemoteFileBytes
	}
	input := io.LimitReader(f, limit+1)
	header, err := io.ReadAll(io.LimitReader(input, audioformat.MaxHeaderBytes))
	if err != nil {
		return entry, err
	}
	if _, err := out.Write(header); err != nil {
		return entry, err
	}
	n, err := io.Copy(out, input)
	if err != nil {
		return entry, err
	}
	if err := ctx.Err(); err != nil {
		return entry, err
	}
	after, err := f.Stat()
	size := int64(len(header)) + n
	if size > maxRemoteFileBytes {
		return entry, fmt.Errorf("RATE_LIMITED: resource file exceeds the read limit")
	}
	if err != nil || before.Size() >= 0 && size != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return entry, fmt.Errorf("RESOURCE_CHANGED: resource file changed during read")
	}
	version := hex.EncodeToString(hash.Sum(nil))
	if expected != "" && version != expected {
		return entry, fmt.Errorf("RESOURCE_CHANGED: resource file no longer matches its indexed version")
	}
	// 有协议文件编号时，同一路径的内容更新保留原身份。加入路径区分硬链接。
	// 缺少编号时以内容摘要区分同名替换。
	objectID := remoteObjectID(before)
	if objectID == "" {
		objectID = version
	}
	identity := sha256.Sum256([]byte(cfg.ExpectedIdentity + "\x00" + name + "\x00" + objectID))
	entry = pluginproto.Entry{RootID: cfg.ID, RelativePath: name, ObservedVersion: version,
		FileIdentity: hex.EncodeToString(identity[:]), LinkCount: 1, SizeBytes: size, MIME: "application/octet-stream"}
	m, ok, err := a.formats.Detect(bytes.NewReader(header), size)
	if probe != nil {
		probe.header, probe.audio = header, ok
	}
	if err == nil && ok {
		entry.MIME, entry.DurationMs = m.MIME, m.DurationMs
	}
	return entry, err
}

func (a *Access) openRemoteFile(ctx context.Context, cfg RootConfig, name, version string) (*Handle, error) {
	return a.snapshotRemoteFile(ctx, nil, cfg, name, version)
}

// 调用方若已检查作品包的根及目录策略，复用该根读取固定版本的文件。
func (a *Access) snapshotRemoteFile(ctx context.Context, root fs.FS, cfg RootConfig, name, version string) (*Handle, error) {
	select {
	case remoteSnapshots <- struct{}{}:
	default:
		return nil, fmt.Errorf("RATE_LIMITED: too many resource snapshots")
	}
	if root == nil {
		opened, _, err := openRemoteRoot(ctx, cfg)
		if err != nil {
			<-remoteSnapshots
			return nil, err
		}
		defer opened.Close()
		root = opened
	}
	tmp, err := os.CreateTemp("", "musicfs-resource-*")
	if err != nil {
		<-remoteSnapshots
		return nil, fmt.Errorf("TEMPORARY_FAILURE: resource snapshot unavailable")
	}
	remove := func() error {
		defer func() { <-remoteSnapshots }()
		return os.Remove(tmp.Name())
	}
	entry, err := a.readRemote(ctx, root, cfg, name, version, tmp)
	if err != nil {
		tmp.Close()
		remove()
		return nil, err
	}
	original, statErr := tmp.Stat()
	readOnly, err := os.Open(tmp.Name())
	tmp.Close()
	if err != nil {
		remove()
		return nil, fmt.Errorf("TEMPORARY_FAILURE: resource snapshot unavailable")
	}
	reopened, reopenedErr := readOnly.Stat()
	if statErr != nil || reopenedErr != nil || !os.SameFile(original, reopened) {
		readOnly.Close()
		remove()
		return nil, fmt.Errorf("RESOURCE_CHANGED: resource snapshot was replaced")
	}
	return &Handle{File: readOnly, Entry: entry, rootID: cfg.ID, path: name, formats: a.formats, removeSnapshot: remove}, nil
}
