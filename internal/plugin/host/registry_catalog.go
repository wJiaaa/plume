// 工具/钩子目录重建、外部启动准入检查与目录克隆等内部辅助函数。
package pluginhost

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

// tryBeginExternalStart 在仅持 L1 (h.mu) 下原子预留全局进程名额并登记在途启动，覆盖 Starting 直至 child.Wait() 完成。
func (h *Host) tryBeginExternalStart(callCtx context.Context, pluginID string) (
	startID uint64,
	startCtx context.Context,
	startCancel context.CancelFunc,
	bindInst func(*runningInstance),
	releaseGlobal func(),
	finishStart func(),
	err *pluginapi.Error,
) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		return 0, nil, nil, nil, nil, nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	if h.reservedProcs >= h.cfg.MaxRunning {
		return 0, nil, nil, nil, nil, nil, pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	}
	if h.reservedProcs == 0 {
		h.zeroProcsCh = make(chan struct{})
	}
	h.reservedProcs++
	h.nextStartID++
	startID = h.nextStartID
	startCtx, startCancel = context.WithCancel(callCtx)
	h.pendingStarts[startID] = &pendingStart{pluginID: pluginID, cancel: startCancel}
	h.startWG.Add(1)

	var (
		relOnce   sync.Once
		boundInst atomic.Pointer[runningInstance]
	)
	bindInst = func(inst *runningInstance) {
		boundInst.Store(inst)
		h.mu.Lock()
		h.allInsts[inst] = struct{}{}
		alreadyClosed := h.closed.Load()
		h.mu.Unlock()
		if alreadyClosed {
			inst.forceKill()
		}
	}
	releaseGlobal = func() {
		relOnce.Do(func() {
			inst := boundInst.Load()
			h.mu.Lock()
			if inst != nil {
				delete(h.allInsts, inst)
			}
			if h.reservedProcs > 0 {
				h.reservedProcs--
				if h.reservedProcs == 0 && h.zeroProcsCh != nil {
					close(h.zeroProcsCh)
					h.zeroProcsCh = nil
				}
			}
			h.mu.Unlock()
		})
	}
	var finOnce sync.Once
	finishStart = func() {
		finOnce.Do(func() {
			h.mu.Lock()
			delete(h.pendingStarts, startID)
			h.mu.Unlock()
			startCancel()
			h.startWG.Done()
		})
	}
	return startID, startCtx, startCancel, bindInst, releaseGlobal, finishStart, nil
}

func (h *Host) rebuildCatalogLocked() {
	h.snapshotSeq++
	var (
		entries []PluginEntry
		tools   []QualifiedTool
	)

	builtinIDs := make([]string, 0, len(h.builtins))
	for id := range h.builtins {
		builtinIDs = append(builtinIDs, id)
	}
	sort.Strings(builtinIDs)
	for _, id := range builtinIDs {
		b := h.builtins[id]
		qtools := make([]QualifiedTool, 0, len(b.manifest.Tools))
		for _, td := range b.manifest.Tools {
			qt := QualifiedTool{
				QualifiedName: id + "/" + td.Name,
				PluginID:      id,
				LocalName:     td.Name,
				Def:           td,
				Builtin:       true,
			}
			qtools = append(qtools, qt)
			tools = append(tools, qt)
		}
		entries = append(entries, PluginEntry{
			ID:           id,
			Version:      b.manifest.Version,
			DisplayName:  b.manifest.DisplayName,
			Builtin:      true,
			Status:       StatusEnabled,
			Generation:   b.instanceGen,
			Tools:        qtools,
			Hooks:        append([]pluginapi.Hook(nil), b.manifest.Hooks...),
			Capabilities: append([]pluginapi.Capability(nil), b.manifest.Capabilities...),
		})
	}

	extIDs := make([]string, 0, len(h.externals))
	for id := range h.externals {
		extIDs = append(extIDs, id)
	}
	sort.Strings(extIDs)
	launcherOK := h.launcher.Available()

	for _, id := range extIDs {
		ep := h.externals[id]
		ep.mu.Lock()
		cand := ep.current
		ep.mu.Unlock()
		if cand == nil {
			continue
		}
		if cand.Disabled() {
			entries = append(entries, PluginEntry{
				ID:             cand.ID,
				Version:        cand.Manifest.Version,
				DisplayName:    cand.Manifest.DisplayName,
				Builtin:        false,
				Status:         StatusDisabled,
				DisabledCode:   cand.DisabledCode,
				DisabledReason: cand.DisabledReason,
			})
			continue
		}
		if !launcherOK {
			entries = append(entries, PluginEntry{
				ID:             cand.ID,
				Version:        cand.Manifest.Version,
				DisplayName:    cand.Manifest.DisplayName,
				Builtin:        false,
				Status:         StatusDisabled,
				DisabledCode:   pluginapi.CodeIsolationUnavailable,
				DisabledReason: "OS isolation backend is unavailable",
				Generation:     cand.Generation,
				Hooks:          append([]pluginapi.Hook(nil), cand.Manifest.Hooks...),
				Capabilities:   append([]pluginapi.Capability(nil), cand.Manifest.Capabilities...),
			})
			continue
		}
		qtools := make([]QualifiedTool, 0, len(cand.Manifest.Tools))
		for _, td := range cand.Manifest.Tools {
			qt := QualifiedTool{
				QualifiedName: cand.ID + "/" + td.Name,
				PluginID:      cand.ID,
				LocalName:     td.Name,
				Def:           td,
				Builtin:       false,
			}
			qtools = append(qtools, qt)
			tools = append(tools, qt)
		}
		entries = append(entries, PluginEntry{
			ID:           cand.ID,
			Version:      cand.Manifest.Version,
			DisplayName:  cand.Manifest.DisplayName,
			Builtin:      false,
			Status:       StatusEnabled,
			Generation:   cand.Generation,
			Tools:        qtools,
			Hooks:        append([]pluginapi.Hook(nil), cand.Manifest.Hooks...),
			Capabilities: append([]pluginapi.Capability(nil), cand.Manifest.Capabilities...),
		})
	}

	h.catalog = Catalog{
		Plugins:     entries,
		Tools:       tools,
		SnapshotSeq: h.snapshotSeq,
	}
}

func checkPreAbortedContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline already exceeded")
		}
		return pluginapi.NewError(pluginapi.CodeCancelled, "request context already cancelled")
	}
	return nil
}

func splitQualifiedTool(qualified string) (pluginID, localName string, ok bool) {
	idx := strings.IndexByte(qualified, '/')
	if idx <= 0 || idx >= len(qualified)-1 {
		return "", "", false
	}
	if strings.IndexByte(qualified[idx+1:], '/') >= 0 {
		return "", "", false
	}
	return qualified[:idx], qualified[idx+1:], true
}

func toolMap(cand *trust.DiscoveredPlugin) map[string]pluginapi.ToolDef {
	if cand == nil || cand.Disabled() {
		return nil
	}
	m := make(map[string]pluginapi.ToolDef, len(cand.Manifest.Tools))
	for _, td := range cand.Manifest.Tools {
		m[td.Name] = td
	}
	return m
}

func hookMap(cand *trust.DiscoveredPlugin) map[pluginapi.Hook]struct{} {
	if cand == nil || cand.Disabled() {
		return nil
	}
	m := make(map[pluginapi.Hook]struct{}, len(cand.Manifest.Hooks))
	for _, h := range cand.Manifest.Hooks {
		m[h] = struct{}{}
	}
	return m
}

func cloneCatalog(c Catalog) Catalog {
	out := Catalog{
		SnapshotSeq: c.SnapshotSeq,
		Plugins:     make([]PluginEntry, len(c.Plugins)),
		Tools:       make([]QualifiedTool, len(c.Tools)),
	}
	copy(out.Tools, c.Tools)
	for i, p := range c.Plugins {
		cp := p
		if len(p.Tools) > 0 {
			cp.Tools = make([]QualifiedTool, len(p.Tools))
			copy(cp.Tools, p.Tools)
		}
		if len(p.Hooks) > 0 {
			cp.Hooks = make([]pluginapi.Hook, len(p.Hooks))
			copy(cp.Hooks, p.Hooks)
		}
		if len(p.Capabilities) > 0 {
			cp.Capabilities = make([]pluginapi.Capability, len(p.Capabilities))
			copy(cp.Capabilities, p.Capabilities)
		}
		out.Plugins[i] = cp
	}
	return out
}
