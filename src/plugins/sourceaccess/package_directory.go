package sourceaccess

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

type packageDirectoryList struct {
	entries []fs.DirEntry
	version string
}

func (a *Access) verifyPackagePath(ctx context.Context, rootID, relative string, options pluginproto.ImportOptions) error {
	root, _, err := a.openPackageResource(ctx, rootID, relative, options)
	if err != nil {
		return err
	}
	root.close()
	return ctx.Err()
}

func samePackageObject(remote bool, previous, current fs.FileInfo) bool {
	if current.Mode()&fs.ModeSymlink != 0 || previous.Mode().Type() != current.Mode().Type() || hasHiddenAttribute(previous) != hasHiddenAttribute(current) {
		return false
	}
	if !remote {
		return os.SameFile(previous, current)
	}
	if remoteObjectID(previous) != remoteObjectID(current) {
		return false
	}
	sameTime := previous.ModTime().Equal(current.ModTime())
	if previous.IsDir() {
		return previous.Size() == current.Size() && sameTime
	}
	// 目录项和打开后的文件可能只在一侧有长度或修改时间（例如 HTTP 的 HEAD 和 GET）。
	return compatibleFileSize(previous.Size(), current.Size()) && (sameTime || previous.ModTime().IsZero() || current.ModTime().IsZero())
}

func compatibleFileSize(a, b int64) bool {
	return a >= -1 && b >= -1 && (a == -1 || b == -1 || a == b)
}

// 本地目录复用文件系统版本。远端有些协议缺少可靠目录时间戳，因此一并记录直接子项的名称与属性。
func readPackageDirectory(ctx context.Context, f fs.File, remote bool, limit int) (packageDirectoryList, error) {
	var list packageDirectoryList
	dir, ok := f.(fs.ReadDirFile)
	if !ok {
		return list, packageFailure("INVALID_ARGUMENT", "Package path must select a directory")
	}
	if !remote {
		local, ok := f.(*os.File)
		if !ok {
			return list, packageFailure("SOURCE_OFFLINE", "Native directory handle unavailable")
		}
		var err error
		list.version, err = directoryVersion(local)
		if err != nil {
			return list, err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return list, err
		}
		batch, err := dir.ReadDir(128)
		if err != nil && err != io.EOF || err == nil && len(batch) == 0 {
			return list, packageFailure("SOURCE_OFFLINE", "Package directory is unreadable")
		}
		if len(list.entries)+len(batch) > limit {
			return list, packageFailure("RATE_LIMITED", "Package enumeration limit exceeded")
		}
		for _, item := range batch {
			name := item.Name()
			if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\\") {
				return list, packageFailure("INVALID_ARGUMENT", "Package contains an ambiguous entry name")
			}
			list.entries = append(list.entries, item)
		}
		if err == io.EOF {
			break
		}
	}
	sort.Slice(list.entries, func(i, j int) bool { return list.entries[i].Name() < list.entries[j].Name() })
	if remote {
		sum := sha256.New()
		for i, entry := range list.entries {
			if i > 0 && entry.Name() == list.entries[i-1].Name() {
				return list, packageFailure("RESOURCE_CHANGED", "Duplicate package directory entry")
			}
			info, err := entry.Info()
			if err != nil {
				return list, packageFailure("SOURCE_OFFLINE", "Package entry attributes unavailable")
			}
			if info.Name() != entry.Name() || info.Mode().Type() != entry.Type() {
				return list, packageFailure("RESOURCE_CHANGED", "Package directory entry changed")
			}
			// 保存目录打开时取得的属性，递归遍历时该目录连接已经归还。
			list.entries[i] = fs.FileInfoToDirEntry(info)
			fmt.Fprintf(sum, "%q:%d:%d:%d:%q:%t\n", entry.Name(), info.Mode(), info.Size(), info.ModTime().UnixNano(), remoteObjectID(info), hasHiddenAttribute(info))
		}
		list.version = fmt.Sprintf("%x", sum.Sum(nil))
	}
	return list, nil
}

func (list packageDirectoryList) verify(ctx context.Context, r scanTree, f fs.File, remote bool, name string) error {
	var version string
	var err error
	if remote {
		fresh, err := r.files.Open(name)
		if err != nil {
			return packageFailure("RESOURCE_CHANGED", "Package directory is no longer available")
		}
		defer fresh.Close()
		after, err := readPackageDirectory(ctx, fresh, true, MaxPackageNodes)
		if err != nil {
			return err
		}
		version = after.version
	} else {
		// readPackageDirectory 已在同一个句柄上验证本机文件类型。
		version, err = directoryVersion(f.(*os.File))
	}
	if err != nil || version != list.version {
		return packageFailure("RESOURCE_CHANGED", "Package directory changed during enumeration")
	}
	return nil
}
