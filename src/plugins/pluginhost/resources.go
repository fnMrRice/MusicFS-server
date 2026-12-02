package pluginhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/plugins/pluginservices"
	"github.com/fnMrRice/MusicFS-server/src/plugins/sourceaccess"
)

type entrySnapshot struct {
	binding          scanBinding
	rootID, identity string
	entries          []pluginproto.Entry
	issues           []string
	excluded         []string
	expires          time.Time
	deadline         time.Time
}

func (w *Worker) handle(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method == "host.permissions.request" {
		return w.requestPermission(ctx, raw)
	}
	if method == "host.runtime.get" {
		var query struct{}
		if err := pluginproto.DecodeOnline(raw, &query); err != nil {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Expected empty runtime query")
		}
		rt := w.runtime
		if w.config.Files != nil && w.config.Files.Scopes != nil {
			rt = pluginservices.WithScopes(rt, w.config.Files.Scopes(ctx))
		}
		return pluginservices.WithValues(ctx, rt, w.config.Values)
	}
	if name := hostPermission(method, raw); name != "" && !w.runtime.Permission[name].Granted {
		return nil, pluginproto.Failure("ACCESS_DENIED", "Plugin permission is not granted")
	}
	if strings.HasPrefix(method, "host.http.") || strings.HasPrefix(method, "host.socket.") || strings.HasPrefix(method, "host.permissions.") {
		return w.network.Handle(ctx, method, raw)
	}
	switch method {
	case "host.file.read", "host.file.write", "host.file.list":
		if w.config.Files == nil {
			return nil, pluginproto.Failure("ACCESS_DENIED", "File service is unavailable")
		}
		return w.config.Files.Handle(ctx, method, raw)
	case "host.config.get":
		return (pluginservices.ReadOnly{Settings: w.config.Settings, Values: w.config.Values}).Handle(ctx, method, raw)
	case "host.database.get", "host.database.compareAndSet":
		return w.database(ctx, method, raw)
	case "host.entries":
		var r pluginproto.EntriesRequest
		if json.Unmarshal(raw, &r) != nil {
			return nil, pluginproto.Failure("ACCESS_DENIED", "invalid request")
		}
		return w.entries(ctx, r)
	case "host.resource.list":
		var r pluginproto.ResourceListRequest
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			return nil, pluginproto.Failure("INVALID_ARGUMENT", "Invalid resource list request")
		}
		return w.listResources(ctx, r)
	case "host.state.get", "host.state.compareAndSet":
		var r pluginproto.StateRequest
		if json.Unmarshal(raw, &r) != nil {
			return nil, pluginproto.Failure("ACCESS_DENIED", "invalid request")
		}
		if r.Key == "root-identities" || strings.HasPrefix(r.Key, "host-rebind-") {
			return nil, pluginproto.Failure("ACCESS_DENIED", "protected state key")
		}
		if method == "host.state.get" {
			return w.state.load(r.Key)
		}
		return w.state.save(r)
	case "host.resource":
		if err := w.state.ready(); err != nil {
			return nil, err
		}
		var r pluginproto.Resource
		if json.Unmarshal(raw, &r) != nil {
			return nil, pluginproto.Failure("ACCESS_DENIED", "invalid request")
		}
		return w.Access.RegisterContext(ctx, sourceaccess.Scope{UserID: w.config.UserID, InstanceID: w.config.InstanceID, TaskID: "provider-resolve"}, r.RootID, r.RelativePath, r.ObservedVersion, 5*time.Minute)
	default:
		return nil, pluginproto.Failure("UNSUPPORTED", "unknown host method")
	}
}

func (w *Worker) listResources(ctx context.Context, r pluginproto.ResourceListRequest) (resource.Page, error) {
	if err := r.Validate(); err != nil {
		return resource.Page{}, err
	}
	grant, err := w.activeScanGrant(r.GrantID, r.RootID)
	if err != nil {
		return resource.Page{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(grant.ctx, cancel)
	defer func() { stop(); cancel() }()
	page, err := w.Access.ListResources(ctx, grant.binding.scope, r.Path, r.Kind, r.Offset, r.Limit)
	if err == nil {
		_, err = w.activeScanGrant(r.GrantID, r.RootID)
	}
	if err != nil {
		return resource.Page{}, err
	}
	return page, nil
}

func (w *Worker) entries(ctx context.Context, r pluginproto.EntriesRequest) (pluginproto.EntriesPage, error) {
	grant, err := w.scanAuthorization(r)
	if err != nil {
		return pluginproto.EntriesPage{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(grant.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err := ctx.Err(); err != nil {
		return pluginproto.EntriesPage{}, err
	}
	if r.Limit < 1 || r.Limit > pluginproto.MaxPageItems {
		return pluginproto.EntriesPage{}, fmt.Errorf("ACCESS_DENIED: invalid page size")
	}
	var snapshot entrySnapshot
	var token string
	offset := 0
	if r.Cursor == "" {
		entries, identity, issues, excluded, err := w.Access.EntriesWithExclusions(ctx, grant.binding.scope)
		if err != nil {
			return pluginproto.EntriesPage{}, err
		}
		var random [16]byte
		rand.Read(random[:])
		token = hex.EncodeToString(random[:])
		now := time.Now()
		idle, lifetime := w.config.snapshotTimeouts()
		snapshot = entrySnapshot{binding: grant.binding, rootID: r.RootID, identity: identity, entries: entries, issues: issues, excluded: excluded, expires: now.Add(idle), deadline: now.Add(lifetime)}
		if len(entries) > r.Limit {
			w.mu.Lock()
			if err := ctx.Err(); err != nil {
				w.mu.Unlock()
				return pluginproto.EntriesPage{}, err
			}
			for id, s := range w.snapshots {
				if !now.Before(s.expires) || !now.Before(s.deadline) {
					delete(w.snapshots, id)
				}
			}
			if len(w.snapshots) >= 16 {
				w.mu.Unlock()
				return pluginproto.EntriesPage{}, fmt.Errorf("RATE_LIMITED: too many scans")
			}
			w.snapshots[token] = snapshot
			w.mu.Unlock()
		}
	} else {
		var off string
		var ok bool
		token, off, ok = strings.Cut(r.Cursor, ":")
		if !ok {
			return pluginproto.EntriesPage{}, fmt.Errorf("ACCESS_DENIED: invalid scan cursor")
		}
		var err error
		offset, err = strconv.Atoi(off)
		if err != nil || offset < 0 {
			return pluginproto.EntriesPage{}, fmt.Errorf("ACCESS_DENIED: invalid scan cursor")
		}
		w.mu.Lock()
		snapshot, ok = w.snapshots[token]
		now := time.Now()
		if ok && (!now.Before(snapshot.expires) || !now.Before(snapshot.deadline)) {
			delete(w.snapshots, token)
			ok = false
		}
		if !ok || snapshot.rootID != r.RootID || !snapshot.binding.equal(grant.binding) || offset > len(snapshot.entries) {
			w.mu.Unlock()
			return pluginproto.EntriesPage{}, fmt.Errorf("RESOURCE_CHANGED: scan cursor expired")
		}
		if err := ctx.Err(); err != nil {
			w.mu.Unlock()
			return pluginproto.EntriesPage{}, err
		}
		idle, _ := w.config.snapshotTimeouts()
		snapshot.expires = now.Add(idle)
		if snapshot.expires.After(snapshot.deadline) {
			snapshot.expires = snapshot.deadline
		}
		w.snapshots[token] = snapshot
		w.mu.Unlock()
		if err := w.Access.CheckRootAccess(r.RootID); err != nil {
			return pluginproto.EntriesPage{}, err
		}
	}
	end := min(offset+r.Limit, len(snapshot.entries))
	page := pluginproto.EntriesPage{Items: snapshot.entries[offset:end], RootIdentity: snapshot.identity, Issues: snapshot.issues}
	if end < len(snapshot.entries) {
		page.NextCursor = token + ":" + strconv.Itoa(end)
	}
	w.mu.Lock()
	g, ok := w.scanGrants[r.GrantID]
	if !ok || g.receipt != nil {
		w.mu.Unlock()
		return pluginproto.EntriesPage{}, fmt.Errorf("ACCESS_DENIED: scan grant already consumed")
	}
	g.receipt = &scanReceipt{page: page, excluded: append([]string{}, snapshot.excluded...)}
	w.scanGrants[r.GrantID] = g
	w.mu.Unlock()
	return page, nil
}
