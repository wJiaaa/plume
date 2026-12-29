// panels_actions.go 负责原生协作面板快捷键、侧聊多实例标签打开/复用/键解析、
// 子智能体任务跳转与停用清理、跨会话跳转、外部引擎元信息及运行时 Hook 挂载。
package collabbridge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/session"
	turnengine "plume/internal/plugin/engine"
)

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

// ToggleSubagentPanel 须在 UI 主线程调用：响应 ⌥⌘U 或斜杠命令切换子智能体右侧面板。
func (b *Bridge) ToggleSubagentPanel() {
	fc := b.frameCtrl()
	if b == nil || b.deps.App == nil || fc == nil || b.deps.SubagentTabs == nil {
		return
	}
	toggleKind := func(kind state.PanelTabKind) {
		if b.deps.FrameHost != nil {
			panelframe.TogglePanelKindShortcut(b.deps.FrameHost, kind)
		}
	}
	turnhost.ToggleSubagentPanel(b.deps.App, fc, b.deps.SubagentTabs, toggleKind, b.OpenSubagentTask)
}

// HandlePanelShortcuts 须在 UI 渲染期调用：注册子智能体（⌥⌘U）与侧边聊天（⌥⌘S）全局面板快捷键。
func (b *Bridge) HandlePanelShortcuts(_ string) bool {
	if b == nil {
		return false
	}
	if b.IsModuleEnabled(subagent.ModuleID) {
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyU, b.ToggleSubagentPanel)
	}
	if b.IsModuleEnabled(collabSideChatModuleID()) {
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyS, func() {
			kind := state.PanelSideChat
			activeSID := ""
			if b.deps.App != nil {
				activeSID = strings.TrimSpace(b.deps.App.ActiveSessionID())
			}
			fc := b.frameCtrl()
			hasTabs := fc != nil && len(fc.MainTabIDsByKind(kind)) > 0
			if (activeSID != "" || hasTabs) && b.deps.FrameHost != nil {
				panelframe.TogglePanelKindShortcut(b.deps.FrameHost, kind)
			}
		})
	}
	return false
}

// OpenSubagentTask 须在 UI 主线程调用：打开或聚焦目标子智能体任务的原生顶层面板标签页并即时切换面板选中任务。
func (b *Bridge) OpenSubagentTask(sessionID, taskID string) {
	fc := b.frameCtrl()
	if b == nil || !b.IsModuleEnabled(subagent.ModuleID) || b.deps.App == nil || fc == nil || b.deps.SubagentTabs == nil {
		return
	}
	activeSID := strings.TrimSpace(b.deps.App.ActiveSessionID())
	sid := cmp.Or(strings.TrimSpace(sessionID), activeSID)
	ref, tid, ok := turnhost.OpenSubagentTask(b.deps.App, fc, b.deps.SubagentTabs, sid, taskID)
	if !ok || tid == "" {
		return
	}
	b.SetSelectedSubagentTaskID(sid, tid)
	if ref.Owner.SessionID == "" && sid != "" {
		ref.Owner.SessionID = sid
	}
	if b.deps.SubagentsHost != nil {
		panelsubagents.OpenTask(b.deps.SubagentsHost, ref, tid, "")
	}
}

// StopSubagentTask 须在 UI 主线程调用：经原生 subagents 模块取消子任务，未装配模块时直接收敛账本并停跑子会话。
func (b *Bridge) StopSubagentTask(sessionID, taskID string) {
	tid := strings.TrimSpace(taskID)
	if b == nil || tid == "" {
		return
	}
	activeSID := ""
	if b.deps.App != nil {
		activeSID = strings.TrimSpace(b.deps.App.ActiveSessionID())
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), activeSID)
	if b.subagents != nil && b.deps.App != nil && b.deps.App.RT != nil {
		b.deps.App.RT.Spawn(func() {
			_, _ = b.subagents.StopTask(b.lifeCtx(), sid, tid, "user_cancelled")
		})
		return
	}
	if b.deps.App != nil && b.deps.App.RT != nil && b.deps.App.RT.Collab != nil && b.deps.App.RT.Collab.Tasks() != nil {
		if rec, ok := b.deps.App.RT.Collab.Tasks().Cancel(tid, delivery.TaskStopAborted); ok && rec.ChildSessionID != "" && b.deps.Turns != nil {
			b.deps.Turns.StopSession(rec.ChildSessionID)
		}
	}
}

// OpenSideChatSession 须在 UI 主线程调用：经多实例顶层面板键打开或聚焦目标原生侧边聊天标签页。
func (b *Bridge) OpenSideChatSession(parentID, sideID string) {
	if b == nil || !b.IsModuleEnabled(collabSideChatModuleID()) {
		return
	}
	activeSID := ""
	if b.deps.App != nil {
		activeSID = strings.TrimSpace(b.deps.App.ActiveSessionID())
	}
	_, _ = b.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: cmp.Or(strings.TrimSpace(parentID), activeSID),
		SideSessionID:   strings.TrimSpace(sideID),
	})
}

// OpenSideChatTab 须在 UI 主线程调用：按强类型请求打开、聚焦或原地复用原生侧边聊天多实例标签页，返回顶层标签 ID。
func (b *Bridge) OpenSideChatTab(req SideChatOpenTabRequest) (int, bool) {
	fc := b.frameCtrl()
	if b == nil || fc == nil {
		return 0, false
	}
	kindStr := string(state.PanelSideChat)
	parentSID := b.resolveSideChatParentSID(fc, req.ParentSessionID)
	sideSID := strings.TrimSpace(req.SideSessionID)
	key := b.resolveSideChatOpenKey(fc, req, parentSID, kindStr, sideSID)
	ref, ok := fc.Open(panelframe.OpenRequest{
		Kind:      state.PanelSideChat,
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: parentSID},
		Key:       key,
		Multiple:  true,
		OpenPanel: true,
	})
	if !ok {
		return 0, false
	}
	if sideSID != "" {
		if b.deps.SideChatHost != nil {
			panelsidechat.BindChildSession(b.deps.SideChatHost, ref.ID, sideSID, "")
		}
		b.SyncVisibleSideChatTab(ref.ID, sideSID)
	}
	return ref.ID, true
}

func (b *Bridge) resolveSideChatParentSID(fc *panelframe.Controller, explicit string) string {
	scopeSID, currentID := "", ""
	if fc != nil {
		scopeSID = strings.TrimSpace(fc.CurrentScope().SessionID)
	}
	if b.deps.App != nil {
		currentID = strings.TrimSpace(b.deps.App.CurrentID)
	}
	return cmp.Or(strings.TrimSpace(explicit), scopeSID, currentID)
}

func (b *Bridge) resolveSideChatOpenKey(fc *panelframe.Controller, req SideChatOpenTabRequest, parentSID, kindStr, sideSID string) string {
	logicalKey := strings.TrimSpace(req.LogicalTabKey)
	var sideKey, tabKey, explicitKey string
	if sideSID != "" {
		sideKey = kindStr + ":" + sideSID
	}
	if logicalKey != "" {
		tabKey = kindStr + ":" + logicalKey
	}
	snap := fc.LayoutSnapshot(parentSID)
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
		if sideKey != "" && fc.RebindTabKey(bareTab.ID, sideKey) {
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
func (b *Bridge) CloseSubsessionPanelsOnUI(pluginID string) {
	if b == nil {
		return
	}
	kind := map[string]state.PanelTabKind{
		subagent.ModuleID:        state.PanelSubagents,
		collabSideChatModuleID(): state.PanelSideChat,
	}[strings.TrimSpace(pluginID)]
	if kind == "" {
		return
	}
	fc := b.frameCtrl()
	if fc != nil && b.deps.FrameHost != nil {
		for _, id := range fc.MainTabIDsByKind(kind) {
			panelframe.ForceClosePanelTab(b.deps.FrameHost, id)
		}
	}
	if fc != nil && b.deps.PopoutTabRefs != nil {
		for _, ref := range b.deps.PopoutTabRefs() {
			if ref.Kind == string(kind) {
				fc.Close(ref.ID, true)
			}
		}
	}
	if b.deps.App != nil {
		b.deps.App.BumpPanelGeom()
		b.deps.App.PluginsSignals().BumpCatalog()
		b.deps.App.PanelSignals().BumpFrame()
	}
}

// OpenSession 须在 UI 主线程调用：校验目标会话存在后原地切焦或在分屏窗格打开。
func (b *Bridge) OpenSession(targetSessionID string, split bool) error {
	sid := strings.TrimSpace(targetSessionID)
	if sid == "" {
		return errors.New("target sessionId is required")
	}
	if b == nil || b.deps.App == nil {
		return errors.New("host unavailable")
	}
	if _, ok := b.deps.App.FindSession(sid); !ok {
		return fmt.Errorf("session %q not found", sid)
	}
	if !split {
		if b.deps.Sessions == nil {
			return errors.New("session controller unavailable")
		}
		b.deps.Sessions.OpenSession(sid)
		return nil
	}
	if b.deps.OpenSplitSession == nil || !b.deps.OpenSplitSession(sid) {
		return errors.New("failed to open split session")
	}
	return nil
}

// EngineMeta 查询指定外部引擎提供方的展示名称与图标名。
func (b *Bridge) EngineMeta(provider string) (string, string, bool) {
	if b == nil || b.deps.PluginRuntime == nil {
		return "", "", false
	}
	if rt := b.deps.PluginRuntime(); rt != nil {
		meta, ok := turnengine.LookupEngineDisplayMeta(rt.AgentRegistry(), provider)
		return meta.DisplayName, meta.Icon, ok
	}
	return "", "", false
}

// AttachRuntime 将 L3 原生协作核心 Hook/级联清理与活跃子智能体自动展板监听绑定到运行期，并返回幂等反注册函数。
func (b *Bridge) AttachRuntime(store *session.Store, baseFilter agent.SessionToolFilter) func() {
	if b == nil || b.Service == nil || b.deps.App == nil || b.deps.App.RT == nil {
		return func() {}
	}
	if prev := b.detachRuntime.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	detachCore := b.Service.AttachRuntime(store, baseFilter, b.onSessionTruncated)

	unsubTasks := func() {}
	if fc := b.frameCtrl(); fc != nil && b.deps.SubagentTabs != nil {
		unsubTasks = turnhost.AttachSubagentAutoRevealListener(
			b.deps.App, b.deps.App.RT, fc, b.deps.SubagentTabs,
			func() bool { return b.IsModuleEnabled(subagent.ModuleID) },
			b.OpenSubagentTask,
		)
	}

	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		b.detachRuntime.CompareAndSwap(&detachFn, nil)
		unsubTasks()
		detachCore()
	}
	b.detachRuntime.Store(&detachFn)
	return detachFn
}

func (b *Bridge) onSessionTruncated(ctx context.Context, sid, parentID, childID string, isSideChat bool, removedToolCallIDs []string) {
	if b != nil && b.sideChat != nil {
		b.sideChat.OnSessionTruncated(ctx, sid, parentID, childID, isSideChat, removedToolCallIDs)
	}
}
