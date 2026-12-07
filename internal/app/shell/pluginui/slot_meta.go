// slot_meta.go 维护外部插件动态面板与侧栏槽位元数据（setBadge/setTitle/setUnread）
// 以及分层模态弹窗遮挡态（设置页不受自身弹窗遮挡，仅受二级弹窗遮挡），全部经 CAS 快照无锁更新。
package pluginui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// SetModalOccluded 协同主窗模态弹窗状态（向后兼容单参入口）：打开时同时遮挡全部槽位，关闭后恢复。
func (m *Manager) SetModalOccluded(occluded bool) {
	m.SetOcclusionState(occluded, false, occluded)
}

// SetOcclusionState 分层同步主窗与设置弹窗的遮挡态：
// SlotSettings 位于设置弹窗内部，仅受上方二级弹窗（secondaryAboveSettings）遮挡，不受 settingsModalOpen 自身遮挡。
func (m *Manager) SetOcclusionState(mainModalOpen, settingsModalOpen, secondaryAboveSettings bool) {
	if m == nil {
		return
	}
	anyOpen := mainModalOpen || settingsModalOpen || secondaryAboveSettings
	var changed bool
	m.mutate(func(next *managerState) bool {
		if next.mainModalOpen == mainModalOpen && next.settingsModalOpen == settingsModalOpen &&
			next.secondaryAboveSettings == secondaryAboveSettings && next.modalOccluded == anyOpen {
			changed = false
			return false
		}
		next.mainModalOpen, next.settingsModalOpen = mainModalOpen, settingsModalOpen
		next.secondaryAboveSettings, next.modalOccluded = secondaryAboveSettings, anyOpen
		changed = true
		return true
	})
	if changed {
		m.invalidate()
	}
}

// IsModalOccluded 报告当前主窗是否存在任意覆盖模态弹窗。
func (m *Manager) IsModalOccluded() bool { return m != nil && m.loadState().modalOccluded }

// IsOccludedFor 报告指定槽位在当前分层模态状态下是否应隐藏原生 WebView 以防止穿透。
func (m *Manager) IsOccludedFor(slot uischema.SlotKind) bool {
	if m == nil {
		return false
	}
	st := m.loadState()
	if slot == uischema.SlotSettings {
		return st.secondaryAboveSettings
	}
	return st.mainModalOpen || st.settingsModalOpen || st.secondaryAboveSettings
}

// SetSlotBadge 更新指定槽位或视图的实时角标计数（负值归零），并在值变化时触发宿主重绘。
func (m *Manager) SetSlotBadge(pluginID, target string, count int) {
	if m == nil {
		return
	}
	key := normalizeMetaKey(pluginID, target)
	if key == "" {
		return
	}
	count = max(0, count)
	var changed bool
	m.mutate(func(next *managerState) bool {
		changed = false
		if next.closed {
			return false
		}
		cur := next.slotMeta[key]
		if cur.HasBadge && cur.BadgeCount == count && (pluginID == "" || cur.PluginID == pluginID) {
			return false
		}
		if pluginID != "" {
			cur.PluginID = strings.TrimSpace(pluginID)
		}
		cur.BadgeCount, cur.HasBadge = count, true
		next.slotMeta[key] = cur
		changed = true
		return true
	})
	if changed {
		m.invalidate()
	}
}

// SetSlotTitle 更新指定槽位或面板标签页的动态标题（空串清除覆写以恢复默认标题），并在值变化时触发宿主重绘。
func (m *Manager) SetSlotTitle(pluginID, target, title string) {
	if m == nil {
		return
	}
	key := normalizeMetaKey(pluginID, target)
	if key == "" {
		return
	}
	trimmed := strings.TrimSpace(title)
	hasTitle := trimmed != ""
	var changed bool
	m.mutate(func(next *managerState) bool {
		changed = false
		if next.closed {
			return false
		}
		cur := next.slotMeta[key]
		if cur.HasTitle == hasTitle && cur.Title == trimmed && (pluginID == "" || cur.PluginID == pluginID) {
			return false
		}
		if pluginID != "" {
			cur.PluginID = strings.TrimSpace(pluginID)
		}
		cur.Title, cur.HasTitle = trimmed, hasTitle
		next.slotMeta[key] = cur
		changed = true
		return true
	})
	if changed {
		m.invalidate()
	}
}

// SetSlotUnread 更新指定槽位或面板标签页的未读红点状态，并在值变化时触发宿主重绘。
func (m *Manager) SetSlotUnread(pluginID, target string, unread bool) {
	if m == nil {
		return
	}
	key := normalizeMetaKey(pluginID, target)
	if key == "" {
		return
	}
	var changed bool
	m.mutate(func(next *managerState) bool {
		changed = false
		if next.closed {
			return false
		}
		cur := next.slotMeta[key]
		if cur.HasUnread && cur.Unread == unread && (pluginID == "" || cur.PluginID == pluginID) {
			return false
		}
		if pluginID != "" {
			cur.PluginID = strings.TrimSpace(pluginID)
		}
		cur.Unread, cur.HasUnread = unread, true
		next.slotMeta[key] = cur
		changed = true
		return true
	})
	if changed {
		m.invalidate()
	}
}

// SlotMeta 查询指定槽位或表面 ID 当前的动态元数据快照。
func (m *Manager) SlotMeta(pluginID, target string) (SlotMeta, bool) {
	if m == nil {
		return SlotMeta{}, false
	}
	st, raw := m.loadState(), strings.TrimSpace(target)
	if raw == "" {
		return SlotMeta{}, false
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && !strings.HasPrefix(raw, externalSlotPrefix) {
		if meta, ok := st.slotMeta[externalSlotKey(pid, raw)]; ok {
			return meta, true
		}
	}
	meta, ok := st.slotMeta[raw]
	return meta, ok
}

// SlotBadgeCount 返回指定外部插件槽位当前的实时角标数，无动态覆写时回落至 fallback。
func (m *Manager) SlotBadgeCount(pluginID, slotID string, fallback int) int {
	if meta, ok := m.SlotMeta(pluginID, slotID); ok && meta.HasBadge {
		return meta.BadgeCount
	}
	return fallback
}

// PanelMeta 返回指定面板标签页当前的动态标题与未读红点，优先匹配多实例 tab 专属键，再回退到面板 kind 键。
func (m *Manager) PanelMeta(tabID int, kind string) (SlotMeta, bool) {
	if m == nil {
		return SlotMeta{}, false
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return SlotMeta{}, false
	}
	st := m.loadState()
	tabMeta, hasTab := st.slotMeta[fmt.Sprintf("%s:%d", kind, tabID)]
	kindMeta, hasKind := st.slotMeta[kind]
	if !hasTab && !hasKind {
		return SlotMeta{}, false
	}
	merged := kindMeta
	if hasTab {
		if tabMeta.HasTitle {
			merged.Title, merged.HasTitle = tabMeta.Title, true
		}
		if tabMeta.HasUnread {
			merged.Unread, merged.HasUnread = tabMeta.Unread, true
		}
		if tabMeta.HasBadge {
			merged.BadgeCount, merged.HasBadge = tabMeta.BadgeCount, true
		}
		if merged.PluginID == "" {
			merged.PluginID = tabMeta.PluginID
		}
	}
	return merged, true
}

func (m *Manager) applySlotMetaAction(pluginID, surfaceID string, act uischema.HostAction) (map[string]any, bool) {
	target := strings.TrimSpace(act.Target)
	if target == "" {
		target = strings.TrimSpace(surfaceID)
	} else if !strings.HasPrefix(target, externalSlotPrefix) && target != surfaceID {
		if _, exists := m.loadState().instances[target]; !exists && strings.TrimSpace(pluginID) != "" {
			target = externalSlotKey(pluginID, target)
		}
	}
	switch act.Kind {
	case uischema.HostActionSetBadge:
		count := extractBadgeCount(act.Payload)
		m.SetSlotBadge(pluginID, target, count)
		return map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "count": count}, true
	case uischema.HostActionSetTitle:
		title := extractPayloadString(act.Payload, "title", "text", "label")
		m.SetSlotTitle(pluginID, target, title)
		return map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "title": title}, true
	case uischema.HostActionSetUnread:
		unread := extractPayloadBool(act.Payload, "unread", "value")
		m.SetSlotUnread(pluginID, target, unread)
		return map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "unread": unread}, true
	default:
		return nil, false
	}
}

func clearSurfaceSlotMetaLocked(next *managerState, surfaceID string) {
	delete(next.slotMeta, surfaceID)
}

func clearPluginSlotMetaLocked(next *managerState, pluginID string) {
	prefix := externalSlotPrefix + pluginID + ":"
	for k, meta := range next.slotMeta {
		if meta.PluginID == pluginID || strings.HasPrefix(k, prefix) {
			delete(next.slotMeta, k)
		}
	}
}

func clearPluginNativeMountsLocked(next *managerState, pluginID string) {
	prefix := externalSlotPrefix + pluginID + ":"
	for k := range next.nativeMounts {
		if strings.HasPrefix(k, prefix) {
			delete(next.nativeMounts, k)
		}
	}
}

// EnsureNativeSlotMounted 按 (surfaceID, generation) 去重异步触发一次 MountUI，唤醒 onDemand 原生轻槽位插件。
func (m *Manager) EnsureNativeSlotMounted(pluginID, generation, slotID, surfaceID string, kind pluginapi.UISlotKind) {
	if m == nil || m.cfg.Runtime == nil || pluginID == "" || surfaceID == "" {
		return
	}
	genKey := firstNonEmptyStr(generation, "gen0")
	shouldMount := false
	m.mutate(func(next *managerState) bool {
		if next.closed || next.nativeMounts[surfaceID] == genKey {
			return false
		}
		if next.nativeMounts == nil {
			next.nativeMounts = map[string]string{}
		}
		next.nativeMounts[surfaceID] = genKey
		shouldMount = true
		return true
	})
	if !shouldMount {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(m.lifeCtx, mountRPCTimeout)
		defer cancel()
		_, err := m.cfg.Runtime.MountUI(ctx, pluginID, pluginapi.UIMountRequest{
			SurfaceID: surfaceID,
			SlotID:    slotID,
			Kind:      kind,
		})
		if err != nil {
			m.mutate(func(next *managerState) bool {
				if next.nativeMounts[surfaceID] != genKey {
					return false
				}
				delete(next.nativeMounts, surfaceID)
				return true
			})
			m.reportError(pluginID, err)
			return
		}
		m.invalidate()
	}()
}

func normalizeMetaKey(pluginID, target string) string {
	raw := strings.TrimSpace(target)
	if raw == "" || strings.HasPrefix(raw, externalSlotPrefix) {
		return raw
	}
	if pid := strings.TrimSpace(pluginID); pid != "" {
		return externalSlotKey(pid, raw)
	}
	return raw
}

func extractBadgeCount(payload map[string]any) int {
	for _, key := range []string{"count", "badge", "value"} {
		switch x := payload[key].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) {
				return max(0, int(x))
			}
		case int:
			return max(0, x)
		case int64:
			return max(0, int(x))
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return max(0, n)
			}
		}
	}
	return 0
}

func extractPayloadString(payload map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := payload[k].(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func extractPayloadBool(payload map[string]any, keys ...string) bool {
	for _, k := range keys {
		if b, ok := payload[k].(bool); ok {
			return b
		}
	}
	return false
}

func detachSurfaceLocked(next *managerState, surfaceID string) *surfaceInstance {
	inst := next.instances[surfaceID]
	if inst == nil {
		return nil
	}
	delete(next.instances, surfaceID)
	if inst.page != nil {
		delete(next.boundPages, inst.page)
	}
	return inst
}

func externalSlotKey(pluginID, slotID string) string {
	return "ext:" + strings.TrimSpace(pluginID) + ":" + strings.TrimSpace(slotID)
}

func panelSurfaceID(kind string, tabID int, multi bool) string {
	if multi {
		return fmt.Sprintf("%s:%d", kind, tabID)
	}
	return kind
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
