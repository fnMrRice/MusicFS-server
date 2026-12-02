package pluginhost

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

// ObservePackage 只向声明作品包能力的实例传递当前授权根内的精确音频批次。
func (w *Worker) ObservePackage(ctx context.Context, entries []pluginproto.Entry) ([]pluginproto.Observation, error) {
	return w.observePackage(ctx, entries, func() error {
		for _, entry := range entries {
			if err := w.verifyPackageEntry(ctx, entry); err != nil {
				return err
			}
		}
		return nil
	})
}

// ObservePackageSnapshot 供宿主在完整快照的前后两次校验之间调用。批次仍须属于相同授权根和目录。
func (w *Worker) ObservePackageSnapshot(ctx context.Context, root pluginproto.ScanRoot, directory string, entries []pluginproto.Entry) ([]pluginproto.Observation, error) {
	return w.observePackage(ctx, entries, func() error {
		if !sourceaccess.ValidPackagePath(directory) {
			return domain.Fail("INVALID_ARGUMENT", "Invalid package snapshot directory")
		}
		for _, entry := range entries {
			if entry.RootID != root.RootID || entry.RelativePath == "." || !sourceaccess.ValidPackagePath(entry.RelativePath) ||
				directory != "." && !strings.HasPrefix(entry.RelativePath, directory+"/") {
				return domain.Fail("ACCESS_DENIED", "Package entry is outside the snapshot directory")
			}
		}
		for _, cfg := range w.Access.Roots() {
			if cfg.ID == root.RootID && cfg.ExpectedIdentity == root.RootIdentity {
				if err := ctx.Err(); err != nil {
					return err
				}
				return w.Access.CheckRootAccess(root.RootID)
			}
		}
		return domain.Fail("ACCESS_DENIED", "Unknown package snapshot root")
	})
}

func (w *Worker) observePackage(ctx context.Context, entries []pluginproto.Entry, verify func() error) ([]pluginproto.Observation, error) {
	if w == nil || w.Access == nil || !w.Supports("library.packages") {
		return nil, domain.Fail("UNSUPPORTED", "Provider does not support package observations")
	}
	if len(entries) < 1 || len(entries) > pluginproto.MaxPageItems {
		return nil, domain.Fail("INVALID_ARGUMENT", "Invalid package observation count")
	}
	request := pluginproto.PackageObserveRequest{Entries: entries}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > pluginproto.MaxMessageBytes/3 {
		return nil, domain.Fail("RATE_LIMITED", "Package observations exceed message limit")
	}
	if err := w.state.ready(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		key := entry.RootID + "\x00" + entry.RelativePath
		if seen[key] {
			return nil, domain.Fail("INVALID_ARGUMENT", "Repeated package source")
		}
		seen[key] = true
	}
	if err := verify(); err != nil {
		return nil, err
	}
	var result pluginproto.PackageObserveResult
	if err := w.peer.Call(ctx, "provider.observePackage", request, &result); err != nil {
		return nil, err
	}
	if len(result.Items) != len(entries) {
		return nil, domain.Fail("PROTOCOL_MISMATCH", "Incomplete package observations")
	}
	identities := map[string]bool{}
	for i, item := range result.Items {
		entry := entries[i]
		if !providerReference(item.ExternalID, 256) || !providerReference(item.SourceRef, 256) || identities[item.ExternalID] || item.RootID != entry.RootID || item.RelativePath != entry.RelativePath || item.ObservedVersion != entry.ObservedVersion || item.SizeBytes != entry.SizeBytes || item.MIME != entry.MIME {
			return nil, domain.Fail("PROTOCOL_MISMATCH", "Package observation does not match its source")
		}
		identities[item.ExternalID] = true
	}
	if err := verify(); err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (w *Worker) verifyPackageEntry(ctx context.Context, entry pluginproto.Entry) error {
	actual, err := w.Access.InspectContext(ctx, entry.RootID, entry.RelativePath)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || !reflect.DeepEqual(actual, entry) {
		return domain.Fail("RESOURCE_CHANGED", "Package source changed during observation")
	}
	return nil
}

// 来源 ID 和引用都是插件的不透明标识，宿主只约束长度与文本有效性。
func providerReference(value string, limit int) bool {
	return len(value) <= limit && strings.TrimSpace(value) != "" && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}
