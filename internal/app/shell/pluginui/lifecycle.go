// lifecycle.go 管理隔离 HTML 插件 WebView 的安全挂载、单窗卡片上限（4）与全局面板上限（6）LRU 回收、
// 视口滚出卸载、活跃实例查询，以及插件停用/退出时的全量销毁与 UnmountUI 通知。
package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// EnsureMounted 按隔离沙箱配置（Untrusted + EphemeralSession + DevToolsDisabled）挂载或复用插件 HTML 视图；
// 严格执行「先绑定 CallerPage → 执行硬上限 LRU 回收 → 加载 SurfaceURL → 异步通知 Runtime.MountUI」顺序。
func (m *Manager) EnsureMounted(win *mygo.Window, desc SurfaceDescriptor) (*surfaceInstance, error) {
	if m == nil {
		return nil, ErrManagerClosed
	}
	norm, err := normalizeDescriptor(desc)
	if err != nil {
		return nil, err
	}
	if norm.Popout {
		win = nil // 副窗视图绝不误用主窗句柄创建。
	}
	var reused, staleOld *surfaceInstance
	var closed, contextUpdated bool
	m.mutate(func(next *managerState) bool {
		reused, staleOld, closed, contextUpdated = nil, nil, next.closed, false
		if closed {
			return false
		}
		reused, staleOld, contextUpdated = tryReuseMountedLocked(next, win, norm)
		return reused != nil || staleOld != nil
	})
	if closed {
		return nil, ErrManagerClosed
	}
	if staleOld != nil {
		m.teardownInstance(staleOld, "replaced")
	}
	if reused != nil {
		if contextUpdated && len(norm.InitialContext) > 0 {
			var parsed any
			if json.Unmarshal(norm.InitialContext, &parsed) == nil {
				m.DispatchHTMLEvent(norm.PluginID, norm.SurfaceID, "context", parsed)
			}
		}
		return reused, nil
	}

	handle, err := m.createIsolatedWebView(win, norm)
	if err != nil {
		return nil, err
	}
	if handle == nil {
		return nil, ErrWebViewUnavailable
	}

	var mounted *surfaceInstance
	var evicted []*surfaceInstance
	var aborted bool
	m.mutate(func(next *managerState) bool {
		mounted, aborted, evicted = nil, next.closed, evicted[:0]
		if aborted {
			return false
		}
		if prev := detachSurfaceLocked(next, norm.SurfaceID); prev != nil {
			evicted = append(evicted, prev)
		}
		next.seq++
		height := next.heights[norm.SurfaceID]
		if height <= 0 && norm.PreferredHeight > 0 {
			height = clampSurfaceHeight(norm.PreferredHeight)
		}
		pg := handle.Page()
		inst := &surfaceInstance{
			desc: norm, win: win, handle: handle, page: pg,
			visible: true, height: height, lastUsedSeq: next.seq,
		}
		next.instances[norm.SurfaceID] = inst
		if pg != nil {
			next.boundPages[pg] = pageBinding{pluginID: norm.PluginID, surfaceID: norm.SurfaceID}
		}
		evicted = append(evicted, collectLRUEvictions(next, norm.SurfaceID, norm.Slot, win, norm.WindowID)...)
		mounted = inst
		return true
	})
	if aborted {
		handle.Destroy()
		return nil, ErrManagerClosed
	}
	m.teardownAll(evicted, "lru_evicted")
	if lErr := handle.LoadURL(SurfaceURL(norm.PluginID, norm.SurfaceID, norm.Entry)); lErr != nil {
		m.rollbackMounted(norm.SurfaceID, handle)
		m.reportError(norm.PluginID, lErr)
		return nil, lErr
	}
	m.notifyMountAsync(norm)
	return mounted, nil
}

// MarkCardVisible 更新对话流卡片的视口可见性；可见时刷新 LRU 序号，滚出视口时立即卸载释放 WebView。
func (m *Manager) MarkCardVisible(surfaceID string, visible bool) {
	if surfaceID = strings.TrimSpace(surfaceID); m == nil || surfaceID == "" {
		return
	}
	var removed *surfaceInstance
	m.mutate(func(next *managerState) bool {
		removed = nil
		inst := next.instances[surfaceID]
		if inst == nil || !isCardSlot(inst.desc.Slot) {
			return false
		}
		if visible {
			next.seq++
			cp := *inst
			cp.visible, cp.lastUsedSeq = true, next.seq
			next.instances[surfaceID] = &cp
			return true
		}
		removed = detachSurfaceLocked(next, surfaceID)
		clearSurfaceGesturesLocked(next, surfaceID)
		return true
	})
	if removed != nil {
		m.teardownInstance(removed, "out_of_viewport")
		m.invalidate()
	}
}

// UnmountSurface 主动卸载单个已挂载视图并清理页面绑定、一次性手势令牌、动态元数据与后端挂载态。
func (m *Manager) UnmountSurface(surfaceID, reason string) {
	if surfaceID = strings.TrimSpace(surfaceID); m == nil || surfaceID == "" {
		return
	}
	var removed *surfaceInstance
	m.mutate(func(next *managerState) bool {
		removed = detachSurfaceLocked(next, surfaceID)
		clearSurfaceGesturesLocked(next, surfaceID)
		clearSurfaceSlotMetaLocked(next, surfaceID)
		return removed != nil
	})
	if removed != nil {
		m.teardownInstance(removed, firstNonEmptyStr(reason, "unmounted"))
		m.invalidate()
	}
}

// UnmountMatching 按断言批量主动卸载匹配的已挂载视图，用于审批结算或预览切页时立即回收 WebView 配额。
func (m *Manager) UnmountMatching(pred func(SurfaceDescriptor) bool, reason string) int {
	if m == nil || pred == nil {
		return 0
	}
	var removed []*surfaceInstance
	m.mutate(func(next *managerState) bool {
		removed = removed[:0]
		for id, inst := range next.instances {
			if inst != nil && pred(inst.desc) {
				removed = append(removed, detachSurfaceLocked(next, id))
				clearSurfaceGesturesLocked(next, id)
				clearSurfaceSlotMetaLocked(next, id)
			}
		}
		return len(removed) > 0
	})
	if len(removed) > 0 {
		m.teardownAll(removed, firstNonEmptyStr(reason, "unmounted"))
		m.invalidate()
	}
	return len(removed)
}

// UnmountPlugin 在插件停用或卸载时立即销毁其全部关联 WebView、解绑页面、清零手势与元数据并通知后端 UnmountUI。
func (m *Manager) UnmountPlugin(pluginID string) {
	if pluginID = strings.TrimSpace(pluginID); m == nil || pluginID == "" {
		return
	}
	var removed []*surfaceInstance
	m.mutate(func(next *managerState) bool {
		removed = removed[:0]
		changed := false
		for id, inst := range next.instances {
			if inst != nil && inst.desc.PluginID == pluginID {
				removed = append(removed, detachSurfaceLocked(next, id))
				delete(next.heights, id)
				clearSurfaceGesturesLocked(next, id)
				changed = true
			}
		}
		for pg, bind := range next.boundPages {
			if bind.pluginID == pluginID {
				delete(next.boundPages, pg)
				changed = true
			}
		}
		beforeG, beforeM, beforeN := len(next.gestures), len(next.slotMeta), len(next.nativeMounts)
		clearPluginGesturesLocked(next, pluginID)
		clearPluginSlotMetaLocked(next, pluginID)
		clearPluginNativeMountsLocked(next, pluginID)
		return changed || len(next.gestures) != beforeG || len(next.slotMeta) != beforeM || len(next.nativeMounts) != beforeN
	})
	if len(removed) > 0 {
		m.teardownAll(removed, "plugin_disabled")
		m.invalidate()
	}
}

// Close 在应用退出时停止后台挂载通知并立即销毁全部活跃插件 WebView、页面绑定、手势令牌与元数据。
func (m *Manager) Close() {
	if m == nil {
		return
	}
	if m.lifeCancel != nil {
		m.lifeCancel()
	}
	m.uiNotif.Clear()
	var removed []*surfaceInstance
	m.mutate(func(next *managerState) bool {
		removed = removed[:0]
		if next.closed && len(next.instances) == 0 && len(next.boundPages) == 0 {
			return false
		}
		next.closed = true
		for _, inst := range next.instances {
			if inst != nil {
				removed = append(removed, inst)
			}
		}
		next.instances, next.boundPages = map[string]*surfaceInstance{}, map[*mygo.Page]pageBinding{}
		next.heights, next.slotMeta, next.nativeMounts = map[string]float32{}, map[string]SlotMeta{}, map[string]string{}
		next.gestures, next.gestureRates = map[string]gestureRecord{}, map[string][]time.Time{}
		return true
	})
	m.teardownAll(removed, "host_closed")
}

// Instance 查询指定 surfaceID 当前活跃的实例快照。
func (m *Manager) Instance(surfaceID string) (*surfaceInstance, bool) {
	if m == nil {
		return nil, false
	}
	inst := m.loadState().instances[strings.TrimSpace(surfaceID)]
	if inst == nil || inst.handle == nil || inst.handle.IsDestroyed() {
		return nil, false
	}
	return inst, true
}

// SurfaceHeight 返回视图经 resize 记录的高度，未设置时返回 fallback。
func (m *Manager) SurfaceHeight(surfaceID string, fallback float32) float32 {
	if m == nil {
		return fallback
	}
	st, id := m.loadState(), strings.TrimSpace(surfaceID)
	if h := st.heights[id]; h > 0 {
		return h
	}
	if inst := st.instances[id]; inst != nil && inst.height > 0 {
		return inst.height
	}
	return fallback
}

// ActiveCounts 返回当前总活跃数、卡片池活跃数与面板池活跃数。
func (m *Manager) ActiveCounts() (total, cards, panels int) {
	if m == nil {
		return 0, 0, 0
	}
	for _, inst := range m.loadState().instances {
		if inst == nil || inst.handle == nil || inst.handle.IsDestroyed() {
			continue
		}
		total++
		if isCardSlot(inst.desc.Slot) {
			cards++
		} else {
			panels++
		}
	}
	return total, cards, panels
}

// UnbindPage 显式解除指定 *mygo.Page 的身份绑定，防止已销毁页面残留映射。
func (m *Manager) UnbindPage(pg *mygo.Page) {
	if m == nil || pg == nil {
		return
	}
	m.mutate(func(next *managerState) bool {
		if _, ok := next.boundPages[pg]; !ok {
			return false
		}
		delete(next.boundPages, pg)
		return true
	})
}

func (m *Manager) rollbackMounted(surfaceID string, handle WebViewHandle) {
	m.mutate(func(next *managerState) bool {
		if inst := next.instances[surfaceID]; inst == nil || inst.handle != handle {
			return false
		}
		detachSurfaceLocked(next, surfaceID)
		clearSurfaceGesturesLocked(next, surfaceID)
		return true
	})
	if handle != nil && !handle.IsDestroyed() {
		handle.Destroy()
	}
}

func (m *Manager) teardownAll(list []*surfaceInstance, reason string) {
	for _, inst := range list {
		m.teardownInstance(inst, reason)
	}
}

func (m *Manager) teardownInstance(inst *surfaceInstance, reason string) {
	if inst == nil {
		return
	}
	if inst.page != nil {
		m.UnbindPage(inst.page)
	}
	if inst.handle != nil && !inst.handle.IsDestroyed() {
		inst.handle.Destroy()
	}
	if m.cfg.Runtime != nil {
		ctx, cancel := context.WithTimeout(context.Background(), unmountRPCTimeout)
		defer cancel()
		if err := m.cfg.Runtime.UnmountUI(ctx, inst.desc.PluginID, pluginapi.UIUnmountBody{
			SurfaceID: inst.desc.SurfaceID, Reason: reason,
		}); err != nil {
			m.reportError(inst.desc.PluginID, err)
		}
	}
}

func (m *Manager) notifyMountAsync(desc SurfaceDescriptor) {
	if m.cfg.Runtime == nil {
		return
	}
	base, sid := m.lifeCtx, desc.SessionID
	if base == nil {
		base = context.Background()
	}
	if sid == "" && m.cfg.SessionIDFn != nil {
		sid = strings.TrimSpace(m.cfg.SessionIDFn())
	}
	slotID, initCtx := firstNonEmptyStr(desc.SlotID, string(desc.Slot)), bytes.Clone(bytes.TrimSpace(desc.InitialContext))
	go func() {
		if base.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(base, mountRPCTimeout)
		defer cancel()
		if _, err := m.cfg.Runtime.MountUI(ctx, desc.PluginID, pluginapi.UIMountRequest{
			SurfaceID: desc.SurfaceID, SlotID: slotID, Kind: pluginapi.UISlotKind(desc.Slot),
			SessionID: sid, Context: initCtx,
		}); err != nil {
			m.reportError(desc.PluginID, err)
		}
	}()
}

func tryReuseMountedLocked(next *managerState, win *mygo.Window, norm SurfaceDescriptor) (reused, stale *surfaceInstance, ctxChanged bool) {
	existing := next.instances[norm.SurfaceID]
	if existing == nil {
		return nil, nil, false
	}
	if existing.handle != nil && !existing.handle.IsDestroyed() &&
		existing.desc.PluginID == norm.PluginID && existing.desc.Generation == norm.Generation &&
		existing.desc.Entry == norm.Entry && existing.desc.Slot == norm.Slot &&
		existing.desc.Popout == norm.Popout && existing.desc.WindowID == norm.WindowID && existing.win == win {
		next.seq++
		cp := *existing
		ctxChanged = len(norm.InitialContext) > 0 && !bytes.Equal(existing.desc.InitialContext, norm.InitialContext)
		cp.desc, cp.visible, cp.lastUsedSeq = norm, true, next.seq
		if h := next.heights[norm.SurfaceID]; h > 0 {
			cp.height = h
		}
		next.instances[norm.SurfaceID] = &cp
		return &cp, nil, ctxChanged
	}
	return nil, detachSurfaceLocked(next, norm.SurfaceID), false
}
