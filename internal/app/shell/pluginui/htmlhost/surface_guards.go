// surface_guards.go 维护外部视图活跃子弹层与阻塞型模态守卫（供设置弹窗/独立页/右侧面板拦截 Escape 与遮罩误关）、
// 窗口归属查询、活跃会话查询、SlotMeta 显式清理与按槽位广播宿主事件。
package htmlhost

import (
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
)

type surfaceOverlayState struct {
	pluginID string
	slot     pluginapi.UISlotKind
	open     bool
}

type surfaceModalState struct {
	pluginID string
	slot     pluginapi.UISlotKind
	windowID string
	popout   bool
	open     bool
}

// NormalizeModalWindowID 归一化模态与关闭确认弹窗的归属窗口标识：主窗口统一为空串 ""，弹出窗保留其窗口 ID。
func NormalizeModalWindowID(windowID string) string {
	id := strings.TrimSpace(windowID)
	if id == "" || id == state.MainWindowID {
		return ""
	}
	return id
}

func (m *Manager) activeTSXSurfaceWindowOwnership(surfaceID string) (windowID string, popout, ok bool) {
	if m == nil {
		return "", false, false
	}
	h := m.tsxHooks.Load()
	if h == nil || h.WindowOwner == nil {
		return "", false, false
	}
	return h.WindowOwner(surfaceID)
}

// ActiveSurfaceWindowOwnership 查询活跃表面（HTML / TSX）的窗口归属与弹出窗标记。
func (m *Manager) ActiveSurfaceWindowOwnership(surfaceID string) (windowID string, popout, ok bool) {
	sid := strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || sid == "" {
		return "", false, false
	}
	m.mu.RLock()
	if !m.st.closed {
		if inst := m.st.instances[sid]; inst != nil && inst.handle != nil {
			h := inst.handle
			winID, isPopout := inst.desc.WindowID, inst.desc.Popout
			m.mu.RUnlock()
			if h.IsDestroyed() {
				return "", false, false
			}
			return winID, isPopout, true
		}
	}
	m.mu.RUnlock()
	return m.activeTSXSurfaceWindowOwnership(sid)
}

// CurrentSessionID 返回宿主当前活跃主会话 ID（未注入或为空时返回空串）。
func (m *Manager) CurrentSessionID() string {
	if m == nil || m.cfg.SessionIDFn == nil {
		return ""
	}
	return strings.TrimSpace(m.cfg.SessionIDFn())
}

// ClearSurfaceSlotMeta 主动清理指定表面 ID 的动态标题/未读/角标元数据，并仅在存在变更时递增 SlotMetaVersion。
func (m *Manager) ClearSurfaceSlotMeta(surfaceID string) bool {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return false
	}
	m.mu.Lock()
	cleared := clearSurfaceSlotMetaLocked(m.st, surfaceID)
	if cleared {
		m.slotMetaVer.Add(1)
	}
	m.mu.Unlock()
	if cleared {
		m.invalidate()
	}
	return cleared
}

// SetSurfaceOverlayOpen 记录指定外部视图表面当前是否存在活跃子弹层（菜单/日历/编辑器/确认框等）。
func (m *Manager) SetSurfaceOverlayOpen(surfaceID string, open bool) {
	pluginID := ""
	var slot pluginapi.UISlotKind
	if open && m != nil {
		// 锁外无锁查询活跃 TSX 表面归属与槽位类型，保证 HasSettingsChildOverlay / HasRailPageOverlay 精确识别 TSX 二级弹窗。
		if pid, _, _, sk, ok := m.activeTSXSurfaceIdentity(surfaceID); ok {
			pluginID = pid
			slot = sk
		}
	}
	m.setSurfaceOverlayState(pluginID, slot, surfaceID, open)
}

func (m *Manager) setSurfaceOverlayState(pluginID string, slot pluginapi.UISlotKind, surfaceID string, open bool) {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return
	}
	pluginID = strings.TrimSpace(pluginID)
	changed := false
	m.mu.Lock()
	if !m.st.closed {
		if m.st.surfaceOverlays == nil {
			m.st.surfaceOverlays = map[string]surfaceOverlayState{}
		}
		if open {
			if pluginID == "" {
				pluginID = PluginIDFromExternalSurface(surfaceID)
			}
			prev, exists := m.st.surfaceOverlays[surfaceID]
			next := surfaceOverlayState{pluginID: pluginID, slot: slot, open: true}
			if !exists || prev != next {
				m.st.surfaceOverlays[surfaceID] = next
				changed = true
			}
		} else if _, exists := m.st.surfaceOverlays[surfaceID]; exists {
			delete(m.st.surfaceOverlays, surfaceID)
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.invalidate()
	}
}

// SetSurfaceModalOpen 记录指定表面当前是否存在阻塞型模态弹窗（如 TSX PlumeDialog / PlumeConfirmDialog / PlumeLightbox），
// 与非模态浮层 SetSurfaceOverlayOpen 正交追踪并绑定归属窗口，确保弹出窗模态绝不遮挡主窗口 WebView。
func (m *Manager) SetSurfaceModalOpen(surfaceID string, open bool) {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return
	}
	pluginID, windowID, slot, popout := "", "", pluginapi.UISlotKind(""), false
	if open {
		if pid, _, _, sk, ok := m.activeTSXSurfaceIdentity(surfaceID); ok {
			pluginID, slot = pid, sk
		}
		if winID, isPopout, ok := m.activeTSXSurfaceWindowOwnership(surfaceID); ok {
			windowID, popout = winID, isPopout
		}
	}
	changed := m.applySurfaceModalLocked(surfaceID, pluginID, windowID, slot, popout, open)
	if changed {
		m.invalidate()
	}
}

func (m *Manager) applySurfaceModalLocked(
	surfaceID, pluginID, windowID string, slot pluginapi.UISlotKind, popout, open bool,
) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.closed {
		return false
	}
	if m.st.surfaceModals == nil {
		m.st.surfaceModals = map[string]surfaceModalState{}
	}
	if !open {
		if _, exists := m.st.surfaceModals[surfaceID]; !exists {
			return false
		}
		delete(m.st.surfaceModals, surfaceID)
		return true
	}
	next := m.resolveSurfaceModalStateLocked(surfaceID, pluginID, windowID, slot, popout)
	prev, exists := m.st.surfaceModals[surfaceID]
	if exists && prev == next {
		return false
	}
	m.st.surfaceModals[surfaceID] = next
	return true
}

func (m *Manager) resolveSurfaceModalStateLocked(
	surfaceID, pluginID, windowID string, slot pluginapi.UISlotKind, popout bool,
) surfaceModalState {
	if inst := m.st.instances[surfaceID]; inst != nil {
		if pluginID == "" {
			pluginID = inst.desc.PluginID
		}
		if slot == "" {
			slot = pluginapi.UISlotKind(inst.desc.Slot)
		}
		if windowID == "" {
			windowID = inst.desc.WindowID
		}
		popout = popout || inst.desc.Popout
	} else if pluginID == "" {
		pluginID = PluginIDFromExternalSurface(surfaceID)
	}
	normWin := NormalizeModalWindowID(windowID)
	return surfaceModalState{
		pluginID: pluginID,
		slot:     slot,
		windowID: normWin,
		popout:   popout || normWin != "",
		open:     true,
	}
}

// HasSlotKindModal 报告指定槽位类型（及可选 pluginID，空串匹配全部插件）下是否存在任意活跃阻塞型模态弹窗。
func (m *Manager) HasSlotKindModal(slot pluginapi.UISlotKind, pluginID string) bool {
	if m == nil || m.st == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	for sid, st := range m.st.surfaceModals {
		if !st.open {
			continue
		}
		effPID, effSlot := m.resolveOverlayOwnerLocked(sid, st.pluginID, st.slot)
		if matchOverlayFilter(effPID, effSlot, pid, slot) {
			return true
		}
	}
	return false
}

// HasMainWindowNonSettingsModal 报告主窗口非设置槽位（独立页/侧栏/主窗面板等）是否存在活跃阻塞型 TSX 模态弹窗。
func (m *Manager) HasMainWindowNonSettingsModal() bool {
	if m == nil || m.st == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	for sid, st := range m.st.surfaceModals {
		if !st.open || st.popout || st.windowID != "" {
			continue
		}
		_, effSlot := m.resolveOverlayOwnerLocked(sid, st.pluginID, st.slot)
		if effSlot == pluginapi.UISlotSettings || effSlot == pluginapi.UISlotNativeSettings {
			continue
		}
		return true
	}
	return false
}

// HasSurfaceOverlay 报告指定表面当前是否存在活跃子弹层。
func (m *Manager) HasSurfaceOverlay(surfaceID string) bool {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	st, ok := m.st.surfaceOverlays[surfaceID]
	return ok && st.open
}

// HasSlotKindOverlay 报告指定槽位类型（及可选 pluginID，空串匹配全部插件）下是否存在任意活跃子弹层。
func (m *Manager) HasSlotKindOverlay(slot pluginapi.UISlotKind, pluginID string) bool {
	if m == nil || m.st == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	for sid, st := range m.st.surfaceOverlays {
		if !st.open {
			continue
		}
		effPID, effSlot := m.resolveOverlayOwnerLocked(sid, st.pluginID, st.slot)
		if matchOverlayFilter(effPID, effSlot, pid, slot) {
			return true
		}
	}
	return false
}

func (m *Manager) resolveOverlayOwnerLocked(surfaceID, pluginID string, slot pluginapi.UISlotKind) (string, pluginapi.UISlotKind) {
	if pluginID == "" {
		pluginID = PluginIDFromExternalSurface(surfaceID)
	}
	return pluginID, slot
}

func matchOverlayFilter(effPID string, effSlot pluginapi.UISlotKind, wantPID string, wantSlot pluginapi.UISlotKind) bool {
	if wantPID != "" && effPID != wantPID {
		return false
	}
	if wantSlot != "" && effSlot != wantSlot {
		return false
	}
	return true
}

// PluginIDFromExternalSurface 从规范外部表面键 "ext:<pluginID>:<slotID>..." 中提取归属插件 ID。
func PluginIDFromExternalSurface(surfaceID string) string {
	if !strings.HasPrefix(surfaceID, externalSlotPrefix) {
		return ""
	}
	rest := strings.TrimPrefix(surfaceID, externalSlotPrefix)
	if idx := strings.IndexByte(rest, ':'); idx > 0 {
		return rest[:idx]
	}
	return ""
}

func clearSurfaceOverlaysLocked(st *managerState, surfaceID string) bool {
	changed := false
	if _, ok := st.surfaceOverlays[surfaceID]; ok {
		delete(st.surfaceOverlays, surfaceID)
		changed = true
	}
	if _, ok := st.surfaceModals[surfaceID]; ok {
		delete(st.surfaceModals, surfaceID)
		changed = true
	}
	if _, ok := st.focusedTermSurfaces[surfaceID]; ok {
		delete(st.focusedTermSurfaces, surfaceID)
		changed = true
	}
	return changed
}

func clearPluginOverlaysLocked(st *managerState, pluginID string) bool {
	changed := false
	prefix := externalSlotPrefix + pluginID + ":"
	for sid, ov := range st.surfaceOverlays {
		if ov.pluginID == pluginID || strings.HasPrefix(sid, prefix) {
			delete(st.surfaceOverlays, sid)
			changed = true
		}
	}
	for sid, md := range st.surfaceModals {
		if md.pluginID == pluginID || strings.HasPrefix(sid, prefix) {
			delete(st.surfaceModals, sid)
			changed = true
		}
	}
	for sid := range st.focusedTermSurfaces {
		if strings.HasPrefix(sid, prefix) {
			delete(st.focusedTermSurfaces, sid)
			changed = true
		}
	}
	return changed
}

// DispatchHostEventToSlot 向指定槽位类型（及可选 pluginID）的当前已挂载外部 TSX 表面广播宿主事件（如窗口重获焦点）。
func (m *Manager) DispatchHostEventToSlot(slot pluginapi.UISlotKind, pluginID, event string, payload json.RawMessage) int {
	event = strings.TrimSpace(event)
	if m == nil || m.st == nil || event == "" {
		return 0
	}
	return m.dispatchTSXHostEvent(slot, strings.TrimSpace(pluginID), "", event, payload)
}
