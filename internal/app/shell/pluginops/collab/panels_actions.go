// panels_actions.go 负责原生协作子会话面板快捷键、侧聊多实例标签打开/复用/键解析、子智能体任务跳转与停用清理。
package collab

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
)

// ToggleSubagentPanel 须在 UI 主线程调用：响应 ⌥⌘U 或斜杠命令切换子智能体右侧面板。
func (h *Host) ToggleSubagentPanel() {
	if h == nil || h.deps.Panels.ToggleSubagentTab == nil {
		return
	}
	h.deps.Panels.ToggleSubagentTab(h.OpenSubagentTask)
}

// HandlePanelShortcuts 须在 UI 渲染期调用：注册子智能体（⌥⌘U）与侧边聊天（⌥⌘S）全局面板快捷键。
func (h *Host) HandlePanelShortcuts(_ string) bool {
	if h == nil {
		return false
	}
	if h.isPluginEnabled(subagentsModuleID) {
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyU, h.ToggleSubagentPanel)
	}
	if h.isPluginEnabled(sideChatModuleID) {
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyS, func() {
			kind := state.PanelSideChat
			activeSID := ""
			if h.app != nil {
				activeSID = strings.TrimSpace(h.app.ActiveSessionID())
			}
			hasTabs := h.deps.Panels.MainTabIDsByKind != nil && len(h.deps.Panels.MainTabIDsByKind(kind)) > 0
			if (activeSID != "" || hasTabs) && h.deps.Panels.TogglePanelKindShortcut != nil {
				h.deps.Panels.TogglePanelKindShortcut(kind)
			}
		})
	}
	return false
}

// OpenSubagentTask 须在 UI 主线程调用：打开或聚焦目标子智能体任务的原生顶层面板标签页并即时切换面板选中任务。
func (h *Host) OpenSubagentTask(sessionID, taskID string) {
	if h == nil || !h.isPluginEnabled(subagentsModuleID) || h.deps.Panels.OpenSubagentTab == nil {
		return
	}
	activeSID := ""
	if h.app != nil {
		activeSID = strings.TrimSpace(h.app.ActiveSessionID())
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), activeSID)
	ref, tid, ok := h.deps.Panels.OpenSubagentTab(sid, taskID)
	if !ok || tid == "" {
		return
	}
	h.SetSelectedSubagentTaskID(sid, tid)
	if h.deps.OnSelectSubagentTask != nil {
		h.deps.OnSelectSubagentTask(ref, sid, tid)
	}
}

// StopSubagentTask 须在 UI 主线程调用：经原生 subagents 模块取消子任务，未注入回调时直接收敛账本并停跑子会话。
func (h *Host) StopSubagentTask(sessionID, taskID string) {
	tid := strings.TrimSpace(taskID)
	if h == nil || tid == "" {
		return
	}
	activeSID := ""
	if h.app != nil {
		activeSID = strings.TrimSpace(h.app.ActiveSessionID())
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), activeSID)
	if h.deps.OnStopSubagentTask != nil {
		h.deps.OnStopSubagentTask(sid, tid)
		return
	}
	if h.rt != nil && h.rt.Collab != nil && h.rt.Collab.Tasks() != nil {
		if rec, ok := h.rt.Collab.Tasks().Cancel(tid, delivery.TaskStopAborted); ok && rec.ChildSessionID != "" && h.turns != nil {
			h.turns.StopSession(rec.ChildSessionID)
		}
	}
}

// SideChatOpenTabRequest 描述原生侧边聊天多实例标签页的强类型打开、复用与聚焦请求。
type SideChatOpenTabRequest struct {
	ParentSessionID string
	SideSessionID   string
	TabID           int
	LogicalTabKey   string
	// ReuseEmpty 控制无显式目标匹配且非 NewTab 时，是否原地复用已打开的空侧聊标签（默认复用；仅当 NewTab=true 时强制新开）。
	ReuseEmpty *bool
	NewTab     bool
}

// OpenSideChatSession 须在 UI 主线程调用：经多实例顶层面板键打开或聚焦目标原生侧边聊天标签页。
func (h *Host) OpenSideChatSession(parentID, sideID string) {
	if h == nil || !h.isPluginEnabled(sideChatModuleID) {
		return
	}
	activeSID := ""
	if h.app != nil {
		activeSID = strings.TrimSpace(h.app.ActiveSessionID())
	}
	_, _ = h.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: cmp.Or(strings.TrimSpace(parentID), activeSID),
		SideSessionID:   strings.TrimSpace(sideID),
	})
}

// OpenSideChatTab 须在 UI 主线程调用：按强类型请求打开、聚焦或原地复用原生侧边聊天多实例标签页，返回顶层标签 ID。
func (h *Host) OpenSideChatTab(req SideChatOpenTabRequest) (int, bool) {
	kindStr := string(state.PanelSideChat)
	if h == nil || h.deps.Panels.OpenTab == nil {
		return 0, false
	}
	parentSID := h.resolveSideChatParentSID(req.ParentSessionID)
	sideSID := strings.TrimSpace(req.SideSessionID)
	key := h.resolveSideChatOpenKey(req, parentSID, kindStr, sideSID)
	ref, ok := h.deps.Panels.OpenTab(PanelOpenRequest{
		Kind:      state.PanelSideChat,
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: parentSID},
		Key:       key,
		Multiple:  true,
		OpenPanel: true,
	})
	if !ok {
		return 0, false
	}
	if sideSID != "" && h.deps.OnBindSideChatTab != nil {
		h.deps.OnBindSideChatTab(ref.ID, sideSID)
	}
	return ref.ID, true
}

func (h *Host) resolveSideChatParentSID(explicit string) string {
	scopeSID, currentID := "", ""
	if h.deps.Panels.CurrentScope != nil {
		scopeSID = strings.TrimSpace(h.deps.Panels.CurrentScope().SessionID)
	}
	if h.app != nil {
		currentID = strings.TrimSpace(h.app.CurrentID)
	}
	return cmp.Or(strings.TrimSpace(explicit), scopeSID, currentID)
}

func (h *Host) resolveSideChatOpenKey(req SideChatOpenTabRequest, parentSID, kindStr, sideSID string) string {
	logicalKey := strings.TrimSpace(req.LogicalTabKey)
	var sideKey, tabKey, explicitKey string
	if sideSID != "" {
		sideKey = kindStr + ":" + sideSID
	}
	if logicalKey != "" {
		tabKey = kindStr + ":" + logicalKey
	}
	var snap PanelLayoutSnapshot
	if h.deps.Panels.LayoutSnapshot != nil {
		snap = h.deps.Panels.LayoutSnapshot(parentSID)
	}
	var bareTab statewf.PanelTabRef
	for _, ref := range snap.Tabs {
		if ref.Kind != kindStr {
			continue
		}
		if (req.TabID > 0 && ref.ID == req.TabID) || (sideKey != "" && ref.Key == sideKey) || (tabKey != "" && ref.Key == tabKey) {
			explicitKey = ref.Key
			break
		}
		if IsBareSideChatTabKey(kindStr, ref.Key) && (bareTab.ID == 0 || ref.ID == snap.ActiveTabID) {
			bareTab = ref
		}
	}
	allowReuse := req.ReuseEmpty == nil || *req.ReuseEmpty
	if explicitKey == "" && bareTab.ID > 0 && !req.NewTab && allowReuse {
		if sideKey != "" && h.deps.Panels.RebindTabKey != nil && h.deps.Panels.RebindTabKey(bareTab.ID, sideKey) {
			explicitKey = sideKey
		} else {
			explicitKey = bareTab.Key
		}
	}
	return cmp.Or(explicitKey, sideKey, tabKey)
}

// IsBareSideChatTabKey 判断侧聊面板标签键是否尚未绑定具体子会话 ID（空串、裸 kind 或纯数字临时后缀）。
func IsBareSideChatTabKey(kindStr, key string) bool {
	if key == "" || key == kindStr {
		return true
	}
	suffix, ok := strings.CutPrefix(key, kindStr+":")
	if !ok || suffix == "" {
		return false
	}
	_, err := strconv.Atoi(suffix)
	return err == nil
}

// CloseSubsessionPanelsOnUI 须在 UI 主线程调用：清理已停用协作模块在主窗与弹出窗中残留的原生面板标签页。
func (h *Host) CloseSubsessionPanelsOnUI(pluginID string) {
	if h == nil {
		return
	}
	kind := map[string]state.PanelTabKind{
		subagentsModuleID: state.PanelSubagents,
		sideChatModuleID:  state.PanelSideChat,
	}[strings.TrimSpace(pluginID)]
	if kind == "" {
		return
	}
	if h.deps.Panels.MainTabIDsByKind != nil && h.deps.Panels.ForceCloseMainTab != nil {
		for _, id := range h.deps.Panels.MainTabIDsByKind(kind) {
			h.deps.Panels.ForceCloseMainTab(id)
		}
	}
	if h.deps.Panels.PopoutTabRefs != nil && h.deps.Panels.CloseTab != nil {
		for _, ref := range h.deps.Panels.PopoutTabRefs() {
			if ref.Kind == string(kind) {
				h.deps.Panels.CloseTab(ref.ID, true)
			}
		}
	}
	if h.app != nil {
		h.app.BumpPanelGeom()
		h.app.PluginsSignals().BumpCatalog()
		h.app.PanelSignals().BumpFrame()
	}
}
