// surface_guards.go 维护原生视图活跃子弹层守卫（供设置弹窗/独立页/右侧面板拦截 Escape 与遮罩误关）、
// 活跃会话查询、SlotMeta 显式清理与按槽位广播宿主事件。
package pluginui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

const hostOverlayStateMethod = "host.overlay_state"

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

// normalizeModalWindowID 归一化模态与关闭确认弹窗的归属窗口标识：主窗口统一为空串 ""，弹出窗保留其窗口 ID。
func normalizeModalWindowID(windowID string) string {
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
	if h == nil || h.windowOwner == nil {
		return "", false, false
	}
	return h.windowOwner(surfaceID)
}

// ActiveSurfaceWindowOwnership 查询活跃表面（HTML / 内置原生 / TSX）的窗口归属与弹出窗标记。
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
		if inst := m.st.nativeInstances[sid]; inst != nil {
			winID := inst.windowID
			m.mu.RUnlock()
			norm := normalizeModalWindowID(winID)
			return winID, norm != "", true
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

// SetSurfaceOverlayOpen 记录指定原生/外部视图表面当前是否存在活跃子弹层（菜单/日历/编辑器/确认框等）。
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
			if pluginID == "" || slot == "" {
				if inst := m.st.nativeInstances[surfaceID]; inst != nil {
					if pluginID == "" {
						pluginID = inst.pluginID
					}
					if slot == "" {
						slot = inst.slot
					}
				} else if pluginID == "" {
					pluginID = pluginIDFromExternalSurface(surfaceID)
				}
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
	pluginID, windowID := "", ""
	var slot pluginapi.UISlotKind
	popout := false
	if open {
		if pid, _, _, sk, ok := m.activeTSXSurfaceIdentity(surfaceID); ok {
			pluginID = pid
			slot = sk
		}
		if winID, isPopout, ok := m.activeTSXSurfaceWindowOwnership(surfaceID); ok {
			windowID = winID
			popout = isPopout
		}
	}
	changed := false
	m.mu.Lock()
	if !m.st.closed {
		if m.st.surfaceModals == nil {
			m.st.surfaceModals = map[string]surfaceModalState{}
		}
		if open {
			if pluginID == "" || slot == "" || (windowID == "" && !popout) {
				if inst := m.st.nativeInstances[surfaceID]; inst != nil {
					if pluginID == "" {
						pluginID = inst.pluginID
					}
					if slot == "" {
						slot = inst.slot
					}
					if windowID == "" {
						windowID = inst.windowID
					}
				} else if inst := m.st.instances[surfaceID]; inst != nil {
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
					pluginID = pluginIDFromExternalSurface(surfaceID)
				}
			}
			normWin := normalizeModalWindowID(windowID)
			next := surfaceModalState{
				pluginID: pluginID,
				slot:     slot,
				windowID: normWin,
				popout:   popout || normWin != "",
				open:     true,
			}
			prev, exists := m.st.surfaceModals[surfaceID]
			if !exists || prev != next {
				m.st.surfaceModals[surfaceID] = next
				changed = true
			}
		} else if _, exists := m.st.surfaceModals[surfaceID]; exists {
			delete(m.st.surfaceModals, surfaceID)
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.invalidate()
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
	if inst := m.st.nativeInstances[surfaceID]; inst != nil {
		if pluginID == "" {
			pluginID = inst.pluginID
		}
		if slot == "" {
			slot = inst.slot
		}
	}
	if pluginID == "" {
		pluginID = pluginIDFromExternalSurface(surfaceID)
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

func pluginIDFromExternalSurface(surfaceID string) string {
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

func (m *Manager) handleHostOverlayStateCall(
	pluginID string,
	slot pluginapi.UISlotKind,
	surfaceID string,
	args json.RawMessage,
	postUI func(func()),
	done func(json.RawMessage, error),
) {
	var body struct {
		Open           *bool `json:"open"`
		ConsumesEscape *bool `json:"consumesEscape"`
	}
	if raw := bytes.TrimSpace(args); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		_ = json.Unmarshal(raw, &body)
	}
	open := false
	switch {
	case body.Open != nil:
		open = *body.Open
	case body.ConsumesEscape != nil:
		open = *body.ConsumesEscape
	}
	m.setSurfaceOverlayState(pluginID, slot, surfaceID, open)
	if done != nil {
		postUI(func() { done(json.RawMessage(`{"ok":true}`), nil) })
	}
}

// DispatchHostEventToSlot 向指定槽位类型（及可选 pluginID）的当前已挂载原生视图广播宿主事件（如窗口重获焦点）。
func (m *Manager) DispatchHostEventToSlot(slot pluginapi.UISlotKind, pluginID, event string, payload json.RawMessage) int {
	event = strings.TrimSpace(event)
	pid := strings.TrimSpace(pluginID)
	if m == nil || m.st == nil || event == "" {
		return 0
	}
	type target struct{ surfaceID, slotID string }
	var targets []target
	m.mu.RLock()
	if !m.st.closed {
		for sid, inst := range m.st.nativeInstances {
			if inst == nil {
				continue
			}
			if slot != "" && inst.slot != slot {
				continue
			}
			if pid != "" && inst.pluginID != pid {
				continue
			}
			targets = append(targets, target{surfaceID: sid, slotID: inst.slotID})
		}
	}
	m.mu.RUnlock()
	sent := 0
	for _, tgt := range targets {
		if m.DispatchHostNativeViewEvent(tgt.surfaceID, tgt.slotID, event, payload) {
			sent++
		}
	}
	return sent
}

// HasSettingsChildOverlay 报告指定插件（空串匹配全部插件）的设置页原生/HTML/TSX 视图当前是否存在活跃子弹层（含下拉/右键菜单，供 Esc 与外侧点击守卫）。
func (a *ExternalUIAdapter) HasSettingsChildOverlay(pluginID string) bool {
	if a == nil || a.cfg.Manager == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	return a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotNativeSettings, pid) ||
		a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotSettings, pid)
}

// HasSettingsModalOpen 报告指定插件（空串匹配全部插件）的设置槽位当前是否存在阻塞型二级模态弹窗（不含非模态浮层），并订阅适配器模态修订号。
func (a *ExternalUIAdapter) HasSettingsModalOpen(pluginID string) bool {
	if a == nil {
		return false
	}
	if a.modalRev != nil {
		_ = a.modalRev.Get()
	}
	if a.cfg.Manager == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	return a.cfg.Manager.HasSlotKindModal(pluginapi.UISlotNativeSettings, pid) ||
		a.cfg.Manager.HasSlotKindModal(pluginapi.UISlotSettings, pid)
}

// HasNativeModalOpen 报告主窗口当前是否存在声明式/TSX 原生模态窗、主窗面板关闭确认框或主窗非设置槽位 TSX 阻塞模态，并订阅适配器模态修订号。
func (a *ExternalUIAdapter) HasNativeModalOpen() bool {
	if a == nil {
		return false
	}
	if a.modalRev != nil {
		_ = a.modalRev.Get()
	}
	if a.nativeSlots != nil && a.nativeSlots.HasModalOpen() {
		return true
	}
	if a.closePromptForWindow("") != nil {
		return true
	}
	return a.cfg.Manager != nil && a.cfg.Manager.HasMainWindowNonSettingsModal()
}

func (a *ExternalUIAdapter) currentOverlayWindowID() string {
	if a != nil && a.cfg.WindowIDFn != nil {
		return normalizeModalWindowID(a.cfg.WindowIDFn())
	}
	return ""
}

// BuildPanelTabOverlay 在当前窗口上下文挂载归属本窗口的外部插件面板关闭确认对话框。
func (a *ExternalUIAdapter) BuildPanelTabOverlay() {
	if a == nil {
		return
	}
	a.BuildPanelTabOverlayForWindow(a.currentOverlayWindowID())
}

// BuildPanelTabOverlayForWindow 仅当挂起的面板关闭确认框归属 windowID 对应窗口时挂载原生确认对话框，防止主窗与弹出窗互串。
func (a *ExternalUIAdapter) BuildPanelTabOverlayForWindow(windowID string) {
	if a == nil {
		return
	}
	wantWinID := normalizeModalWindowID(windowID)
	ver := ui.NewSignal(a.promptNotif.Version())
	ui.OnCleanup(a.promptNotif.Watch(ui.Current(), func() { ver.Set(a.promptNotif.Version()) }))
	ui.DynamicOn(func() *panelClosePrompt {
		_ = ver.Get()
		return a.closePromptForWindow(wantWinID)
	}, func(prompt *panelClosePrompt) {
		if prompt != nil {
			a.renderPanelCloseOverlayModal(prompt)
		}
	})
}

// bumpModalRev 递增模态修订号信号；在活跃 UI 构建/回调期内通过 ctx.Post 切出构建作用域，避免触发 MyGo OwnedWrites。
func (a *ExternalUIAdapter) bumpModalRev() {
	if a == nil || a.modalRev == nil {
		return
	}
	if c := theme.TryCurrentUI(); c != nil {
		c.Post(func() {
			if a.modalRev != nil {
				a.modalRev.Set(a.modalRev.Peek() + 1)
			}
		})
		return
	}
	a.modalRev.Set(a.modalRev.Peek() + 1)
}

func (a *ExternalUIAdapter) notifyClosePromptChanged() {
	if a == nil {
		return
	}
	a.promptNotif.Notify()
	a.bumpModalRev()
	if a.cfg.Manager != nil {
		a.cfg.Manager.invalidate()
	}
}

// HasRailPageOverlay 报告指定独立页（含配套左侧栏槽位）当前是否存在活跃内部浮层（如详情层/搜索框/确认弹窗）。
func (a *ExternalUIAdapter) HasRailPageOverlay(pageID string) bool {
	pageID = strings.TrimSpace(pageID)
	if a == nil || a.cfg.Manager == nil || pageID == "" || !strings.HasPrefix(pageID, externalSlotPrefix) {
		return false
	}
	if a.cfg.Manager.HasSurfaceOverlay(pageID) {
		return true
	}
	if snap := a.catalogSnapshot(); snap != nil {
		if sb, ok := snap.pageSidebarByPageID[pageID]; ok {
			if a.cfg.Manager.HasSurfaceOverlay(externalSlotKey(sb.PluginID, sb.Slot.ID)) {
				return true
			}
		}
		if hdr, ok := snap.pageHeaderByPageID[pageID]; ok {
			if a.cfg.Manager.HasSurfaceOverlay(externalSlotKey(hdr.PluginID, hdr.Slot.ID)) {
				return true
			}
		}
	}
	if pid := pluginIDFromExternalSurface(pageID); pid != "" {
		return a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPage, pid) ||
			a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPageSidebar, pid) ||
			a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPageHeader, pid)
	}
	return false
}

func (a *ExternalUIAdapter) hasPanelEscapeOverlay(tabID int, kind string) bool {
	if a == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return false
	}
	if a.hasClosePromptMatching(func(cur *panelClosePrompt) bool {
		return cur.tabID == tabID && cur.kind == kind
	}) {
		return true
	}
	if a.cfg.Manager == nil {
		return false
	}
	tabSurfaceID := fmt.Sprintf("%s:%d", kind, tabID)
	if a.cfg.Manager.HasSurfaceOverlay(tabSurfaceID) || a.cfg.Manager.HasFocusedTerminal(tabSurfaceID) {
		return true
	}
	e, ok := a.findSlot(pluginapi.UISlotPanel, kind)
	if !ok || !e.Slot.MultiInstance {
		return a.cfg.Manager.HasSurfaceOverlay(kind) || a.cfg.Manager.HasFocusedTerminal(kind)
	}
	return false
}

func (a *ExternalUIAdapter) setClosePrompt(prompt *panelClosePrompt) {
	if prompt == nil {
		return
	}
	winID := normalizeModalWindowID(prompt.windowID)
	a.updateClosePrompts(func(next map[string]*panelClosePrompt) bool {
		next[winID] = prompt
		return true
	})
}

func (a *ExternalUIAdapter) deleteClosePrompt(target *panelClosePrompt) bool {
	if target == nil {
		return false
	}
	winID := normalizeModalWindowID(target.windowID)
	return a.updateClosePrompts(func(next map[string]*panelClosePrompt) bool {
		if next[winID] != target {
			return false
		}
		delete(next, winID)
		return true
	})
}
