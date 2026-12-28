package sourceaccess

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

// PackageSnapshot 保留完整的有限目录树，不受音频扫描的递归开关裁剪。
func (a *Access) PackageSnapshot(ctx context.Context, rootID, relative string, options pluginproto.ImportOptions) (PackageTree, error) {
	return a.packageSnapshot(ctx, rootID, relative, options, nil)
}

// MetadataFilter 在打开文件之前按相对路径、长度和格式声明筛选候选。
type MetadataFilter func(path string, size int64, audioCandidate bool) bool

// PackageMetadataSnapshot 枚举同一授权目录树，只读取符合条件的候选资料。未知文件长度为 -1。
func (a *Access) PackageMetadataSnapshot(ctx context.Context, rootID, relative string, options pluginproto.ImportOptions, wantFile MetadataFilter) (PackageTree, error) {
	if wantFile == nil {
		return PackageTree{}, packageFailure("INVALID_ARGUMENT", "Package metadata selection is required")
	}
	return a.packageSnapshot(ctx, rootID, relative, options, wantFile)
}

func (a *Access) packageSnapshot(ctx context.Context, rootID, relative string, options pluginproto.ImportOptions, wantFile MetadataFilter) (PackageTree, error) {
	ctx, cancel := context.WithTimeout(ctx, a.PackageSnapshotTimeout(rootID))
	defer cancel()
	r, scope, err := a.openPackageResource(ctx, rootID, relative, options)
	if err != nil {
		return PackageTree{}, err
	}
	defer r.close()
	cfg := a.roots[rootID]
	remote := cfg.Remote()
	tree := PackageTree{RelativePath: relative, RootIdentity: scope.RootIdentity, Entries: []PackageEntry{}}
	visited, pathBytes := 0, 0
	var visit func(string, int, fs.DirEntry) error
	visit = func(local string, depth int, listed fs.DirEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > MaxPackageDepth {
			return packageFailure("RATE_LIMITED", "Package depth limit exceeded")
		}
		source := path.Join(relative, local)
		var info fs.FileInfo
		var err error
		if remote && listed != nil {
			info, err = listed.Info()
		} else {
			info, err = r.stat(source)
		}
		if err != nil {
			return packageFailure("SOURCE_OFFLINE", "Package entry is unreadable")
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return packageFailure("ACCESS_DENIED", "Linked package entries are not allowed")
		}
		if source != "." && pluginproto.Excludes(scope.ExcludePatterns, source) {
			return nil
		}
		excluded, err := excludedByPolicy(r.stat, scope, source, info)
		if err != nil {
			return packageFailure("SOURCE_OFFLINE", "Package exclusion state is unavailable")
		}
		if excluded {
			if local == "." {
				return packageFailure("ACCESS_DENIED", "Package directory is excluded")
			}
			return nil
		}
		if !ValidPackagePath(source) {
			return packageFailure("INVALID_ARGUMENT", "Package contains an ambiguous file name")
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return packageFailure("UNSUPPORTED", "Package contains a non-regular entry")
		}
		if local == "." && !info.IsDir() {
			return packageFailure("INVALID_ARGUMENT", "Package path must select a directory")
		}
		pathBytes += len(local) + len(source)
		if pathBytes > MaxPackagePathBytes {
			return packageFailure("RATE_LIMITED", "Package entry budget exceeded")
		}
		if !info.IsDir() && wantFile != nil && !wantFile(local, info.Size(), a.formats.SupportsPackageExtension(local)) {
			return nil
		}
		f, err := r.files.Open(source)
		if err != nil {
			return packageFailure("SOURCE_OFFLINE", "Package entry is unreadable")
		}
		actual, err := f.Stat()
		if err != nil || !samePackageObject(remote, info, actual) {
			f.Close()
			return packageFailure("RESOURCE_CHANGED", "Package entry changed while opening")
		}
		if !remote {
			defer f.Close()
		}
		entry := PackageEntry{Path: local, SourcePath: source, Name: path.Base(source), Kind: "directory"}
		if info.IsDir() {
			list, err := readPackageDirectory(ctx, f, remote, MaxPackageNodes-1-visited)
			// 远端复核时重新枚举，先归还本层句柄，避免递归占满 FTP 并发连接。
			if remote {
				f.Close()
			}
			if err != nil {
				return err
			}
			visited += len(list.entries)
			entry.Version = list.version
			tree.Entries = append(tree.Entries, entry)
			for _, child := range list.entries {
				if child.Type()&fs.ModeSymlink != 0 {
					return packageFailure("ACCESS_DENIED", "Linked package entries are not allowed")
				}
				if err = visit(path.Join(local, child.Name()), depth+1, child); err != nil {
					return err
				}
			}
			if err := list.verify(ctx, r, f, remote, source); err != nil {
				return err
			}
		} else {
			err := a.describePackageFile(ctx, cfg, f, &entry)
			if remote {
				f.Close()
			}
			if err != nil {
				return err
			}
			tree.Entries = append(tree.Entries, entry)
		}
		current, err := r.stat(source)
		if err != nil || !samePackageObject(remote, info, current) {
			return packageFailure("RESOURCE_CHANGED", "Package path changed during enumeration")
		}
		if remote && !info.IsDir() {
			for _, reported := range [...]int64{info.Size(), actual.Size(), current.Size()} {
				if !compatibleFileSize(reported, entry.SizeBytes) {
					return packageFailure("RESOURCE_CHANGED", "Package file length changed during inspection")
				}
			}
		}
		return nil
	}
	if err = visit(".", 0, nil); err != nil {
		return PackageTree{}, err
	}
	if err = a.verifyPackagePath(ctx, rootID, relative, options); err != nil {
		return PackageTree{}, err
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		return PackageTree{}, err
	}
	tree.Signature = fmt.Sprintf("%x", sha256.Sum256(raw))
	return tree, nil
}

func (a *Access) describePackageFile(ctx context.Context, cfg RootConfig, f fs.File, entry *PackageEntry) error {
	var audio bool
	var err error
	var header io.ReaderAt
	if cfg.Remote() {
		var probe remoteFileProbe
		entry.Entry, err = a.readRemoteFile(ctx, f, cfg, entry.SourcePath, "", nil, &probe)
		if err != nil {
			return err
		}
		audio, header = probe.audio, bytes.NewReader(probe.header)
	} else {
		file, ok := f.(*os.File)
		if !ok {
			return packageFailure("SOURCE_OFFLINE", "Native file handle unavailable")
		}
		entry.Entry, err = describe(file, cfg.ID, entry.SourcePath, a.formats)
		if err != nil {
			return packageFailure("SOURCE_OFFLINE", "Package file could not be inspected")
		}
		_, audio, err = a.formats.Detect(file, entry.Entry.SizeBytes)
		if err != nil {
			return packageFailure("SOURCE_OFFLINE", "Package format detection failed")
		}
		header = file
	}
	entry.SizeBytes, entry.Version = entry.Entry.SizeBytes, entry.Entry.ObservedVersion
	// UTF-16 抓轨日志的 BOM 也可能匹配 MPEG 帧头，CUE 和日志始终按附件处理。
	ext := strings.ToLower(path.Ext(entry.Name))
	if audio && ext != ".cue" && ext != ".log" {
		entry.Kind, entry.MIME = "audio", entry.Entry.MIME
	} else {
		entry.Kind = "attachment"
		entry.MIME, entry.AttachmentKind, err = packageAttachment(header, entry.SizeBytes)
		if err != nil {
			return err
		}
	}
	if !cfg.Remote() {
		current, err := describe(f.(*os.File), cfg.ID, entry.SourcePath, a.formats)
		if err != nil || current.ObservedVersion != entry.Version {
			return packageFailure("RESOURCE_CHANGED", "Package file changed during inspection")
		}
	}
	return nil
}

func directoryVersion(f *os.File) (string, error) {
	info, err := f.Stat()
	if err != nil || !info.IsDir() {
		return "", packageFailure("RESOURCE_CHANGED", "Package directory changed")
	}
	identity, err := fileIdentity(f)
	if err != nil {
		return "", packageFailure("SOURCE_OFFLINE", "Package directory identity is unavailable")
	}
	version, err := ObservedVersion(f, info, identity)
	if err != nil {
		return "", packageFailure("SOURCE_OFFLINE", "Package directory version is unavailable")
	}
	return version, nil
}

func packageAttachment(f io.ReaderAt, size int64) (string, string, error) {
	header := make([]byte, min(size, 512))
	if len(header) > 0 {
		n, err := f.ReadAt(header, 0)
		if err != nil && err != io.EOF || n != len(header) {
			return "", "", packageFailure("RESOURCE_CHANGED", "Package attachment changed while reading")
		}
	}
	mime := http.DetectContentType(header)
	switch mime {
	case "image/png", "image/jpeg", "image/gif":
		return mime, "image", nil
	}
	if strings.HasPrefix(mime, "text/plain") {
		return "text/plain; charset=utf-8", "text", nil
	}
	return "application/octet-stream", "download", nil
}
