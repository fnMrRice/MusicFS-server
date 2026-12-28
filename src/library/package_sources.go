package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type PackageEntry = sourceaccess.PackageEntry
type PackageDirectory = sourceaccess.PackageDirectory
type PackageDirectories = sourceaccess.PackageDirectories

// PackageSnapshot 仅供宿主持久化和核对；公开接口必须另行转换相对源路径。
type PackageSnapshot struct {
	ProviderID, RootID, RelativePath, RootIdentity, ConfigRevision, Signature string
	Entries                                                                   []PackageEntry
}

func (s *Service) packageLease(ctx context.Context, owner, provider string) (*ReadLease, error) {
	lease, err := s.HoldRead(ctx, owner, provider)
	if err != nil {
		return nil, packageSourceError(err)
	}
	w := lease.runtime.Worker
	if w == nil || w.Access == nil {
		lease.Close()
		return nil, domain.Fail("SOURCE_OFFLINE", "Package provider is offline")
	}
	if !w.Supports("library.packages") {
		lease.Close()
		return nil, domain.Fail("UNSUPPORTED", "Provider does not support package imports")
	}
	select {
	case <-w.Done():
		lease.Close()
		return nil, domain.Fail("SOURCE_OFFLINE", "Package provider is offline")
	default:
	}
	return lease, nil
}

func packageImportOptions(r Runtime, root string) pluginproto.ImportOptions {
	if options, ok := r.RootImportDefaults[root]; ok {
		return options
	}
	return r.ImportDefaults
}

func (s *Service) BrowsePackageDirectories(ctx context.Context, owner, provider, root, path string) (PackageDirectories, error) {
	lease, err := s.packageLease(ctx, owner, provider)
	if err != nil {
		return PackageDirectories{}, err
	}
	defer lease.Close()
	r := lease.runtime
	result, err := r.Worker.Access.PackageDirectories(lease.Context(), root, path, packageImportOptions(r, root))
	return result, packageSourceError(err)
}

func (s *Service) PackageSourceSnapshot(ctx context.Context, owner, provider, root, path string) (PackageSnapshot, error) {
	lease, err := s.packageLease(ctx, owner, provider)
	if err != nil {
		return PackageSnapshot{}, err
	}
	defer lease.Close()
	return packageSnapshot(lease.Context(), lease.runtime, root, path)
}

// PackageMetadataEntries 只检查资料候选，供创建草稿使用。导入时另行核对完整目录。
func (s *Service) PackageMetadataEntries(ctx context.Context, owner, provider, root, path string, wantFile sourceaccess.MetadataFilter) ([]PackageEntry, error) {
	lease, err := s.packageLease(ctx, owner, provider)
	if err != nil {
		return nil, err
	}
	defer lease.Close()
	r := lease.runtime
	tree, err := r.Worker.Access.PackageMetadataSnapshot(lease.Context(), root, path, packageImportOptions(r, root), wantFile)
	if err != nil {
		return nil, packageSourceError(err)
	}
	setPackageRootName(r, root, &tree)
	return tree.Entries, nil
}

func setPackageRootName(r Runtime, root string, tree *sourceaccess.PackageTree) {
	if tree.RelativePath == "." && len(tree.Entries) > 0 {
		name := r.RootNames[root]
		if name == "" {
			name = root
		}
		tree.Entries[0].Name = name
	}
}

func packageSnapshot(ctx context.Context, r Runtime, root, path string) (PackageSnapshot, error) {
	tree, err := r.Worker.Access.PackageSnapshot(ctx, root, path, packageImportOptions(r, root))
	if err != nil {
		return PackageSnapshot{}, packageSourceError(err)
	}
	setPackageRootName(r, root, &tree)
	result := PackageSnapshot{ProviderID: r.ID, RootID: root, RelativePath: tree.RelativePath, RootIdentity: tree.RootIdentity, ConfigRevision: r.ConfigRevision, Entries: tree.Entries}
	raw, err := json.Marshal(result)
	if err != nil {
		return PackageSnapshot{}, domain.Fail("TEMPORARY_FAILURE", "Package snapshot could not be encoded")
	}
	result.Signature = fmt.Sprintf("%x", sha256.Sum256(raw))
	return result, nil
}

// PackageReader 提供固定版本的作品包字节。远端文件由已核对内容摘要的只读快照提供。
type PackageReader interface {
	io.ReaderAt
	Validate() error
}

// PackageSourceOpen 的调用方须在结束读取后释放租约及读取句柄。
func (s *Service) PackageSourceOpen(ctx context.Context, owner, provider, root, path, version string) (PackageReader, func(), error) {
	lease, err := s.packageLease(ctx, owner, provider)
	if err != nil {
		return nil, nil, err
	}
	r := lease.runtime
	scope := sourceaccess.Scope{UserID: owner, InstanceID: provider, TaskID: domain.NewID(), AssetID: version}
	h, err := r.Worker.Access.OpenPackageFile(lease.Context(), scope, root, path, version, packageImportOptions(r, root))
	if err != nil {
		lease.Close()
		return nil, nil, packageSourceError(err)
	}
	var reader PackageReader = h
	closeReader := h.Close
	if !r.Worker.Access.RemoteRoot(root) {
		stable, err := h.Stable(lease.Context())
		h.Close()
		if err != nil {
			lease.Close()
			return nil, nil, packageSourceError(err)
		}
		reader, closeReader = stable, stable.Close
	}
	return reader, sync.OnceFunc(func() {
		closeReader()
		lease.Close()
	}), nil
}

// 底层文件系统错误和插件错误可能带物理路径，此边界只保留已知错误码。
func packageSourceError(err error) error {
	if err == nil {
		return nil
	}
	code := "TEMPORARY_FAILURE"
	var failure *domain.Error
	switch {
	case errors.As(err, &failure):
		code = failure.Code
	case errors.Is(err, context.Canceled):
		code = "CANCELED"
	case errors.Is(err, fs.ErrPermission):
		code = "ACCESS_DENIED"
	case errors.Is(err, fs.ErrNotExist):
		code = "NOT_FOUND"
	default:
		code = strings.SplitN(err.Error(), ":", 2)[0]
	}
	switch code {
	case "INVALID_ARGUMENT", "ACCESS_DENIED", "NOT_FOUND", "SOURCE_OFFLINE", "RESOURCE_CHANGED", "UNSUPPORTED", "CANCELED", "RATE_LIMITED", "CONFLICT", "PLUGIN_DISABLED", "PROTOCOL_MISMATCH":
	default:
		code = "TEMPORARY_FAILURE"
	}
	return domain.Fail(code, "Package source operation failed")
}
