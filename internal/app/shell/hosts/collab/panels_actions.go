// panels_actions.go 负责原生协作面板快捷键、侧聊多实例标签打开与复用、
// 子智能体任务跳转、跨会话跳转、外部引擎元信息及运行时 Hook 挂载。
package collabbridge

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	turnengine "plume/internal/plugin/engine"
)

// SideChatOpenTabRequest 描述原生侧边聊天多实例标签页的强类型打开、复用与聚焦请求。
type SideChatOpenTabRequest struct {
	ParentSessionID string
	SideSessionID   string
	TabID           int
	NewTab          bool
}

// ToggleSubagentPanel 须在 UI 主线程调用：响应 ⌥⌘U 或斜杠命令切换子智能体右侧面板。
func (b *Bridge) ToggleSubagentPanel() {
	fc := b.frameCtrl()
	if b == nil || b.deps.App == nil || fc == nil || b.deps.SubagentTabs == nil {
		return
	}
	toggleKind := func(kind statewf.PanelTabKind) {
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
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyU, b.ToggleSubagentPanel)
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyS, func() {
		kind := statewf.PanelSideChat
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
	return false
}

// OpenSubagentTask 须在 UI 主线程调用：打开或聚焦目标子智能体任务的原生顶层面板标签页并即时切换面板选中任务。
func (b *Bridge) OpenSubagentTask(sessionID, taskID string) {
	fc := b.frameCtrl()
	if b == nil || b.deps.App == nil || fc == nil || b.deps.SubagentTabs == nil {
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

// OnSessionStoppedOnUI 须在 UI 主线程调用：响应主会话暂停，级联停跑该会话下全部排队与运行中的本地子智能体。
func (b *Bridge) OnSessionStoppedOnUI(sessionID string) {
	b.CancelParentSubagentsOnUI(sessionID, delivery.TaskStopParentStopped)
	if b != nil && b.spawn != nil {
		b.spawn.OnSessionStopped(sessionID)
	}
}

// CancelParentSubagentsOnUI 须在 UI 主线程调用：先撤出子智能体内存队列并递增代际，
// 再对本地托管在跑子智能体标记停止中并同帧同步中止其会话（绝不误杀独立侧聊与派生会话）。
func (b *Bridge) CancelParentSubagentsOnUI(parentID, reason string) int {
	pid := strings.TrimSpace(parentID)
	if b == nil || b.Service == nil || pid == "" {
		return 0
	}
	var (
		queuedIDs  []string
		runningIDs []string
	)
	if b.subagents != nil {
		plan := b.subagents.BeginCancelAllForParent(pid, reason)
		queuedIDs = plan.QueuedTaskIDs
		runningIDs = make([]string, 0, len(plan.RunningTasks))
		for _, rt := range plan.RunningTasks {
			if rt.TaskID != "" {
				runningIDs = append(runningIDs, rt.TaskID)
			}
		}
	}
	affected, terminalIDs := b.Service.CancelLocalSubagentsOnUI(pid, reason, queuedIDs, runningIDs)
	if b.subagents != nil && len(terminalIDs) > 0 {
		b.subagents.ReleaseCancelledRuns(pid, terminalIDs)
	}
	return affected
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

// OpenSideChatSession 须在 UI 主线程调用：以侧聊绑定子会话 ID 为唯一真源打开、聚焦或新建原生侧边聊天标签页。
func (b *Bridge) OpenSideChatSession(parentID, sideID string) {
	if b == nil {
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

// OpenSideChatTab 须在 UI 主线程调用：以 SideChatHost 绑定子会话 ID 为唯一真源，
// 按显式 TabID、已绑定 SideSessionID、未绑定空标签顺序聚焦/复用，必要时新开独立顶层标签，返回标签 ID。
func (b *Bridge) OpenSideChatTab(req SideChatOpenTabRequest) (int, bool) {
	fc := b.frameCtrl()
	if b == nil || fc == nil {
		return 0, false
	}
	kindStr := string(statewf.PanelSideChat)
	parentSID := b.resolveSideChatParentSID(fc, req.ParentSessionID)
	sideSID := strings.TrimSpace(req.SideSessionID)
	sh := b.deps.SideChatHost

	bindAndSync := func(tabID int) {
		cid := cmp.Or(sideSID, panelsidechat.BoundChildSessionID(sh, tabID))
		if sideSID != "" && sh != nil {
			panelsidechat.BindChildSession(sh, tabID, sideSID, "")
		}
		if cid != "" {
			b.SyncVisibleSideChatTab(tabID, cid)
		}
	}

	if req.TabID > 0 {
		if ref, ok := fc.TabByID(req.TabID); ok && ref.Kind == kindStr && fc.RevealOrFocusTab(ref.ID) {
			bindAndSync(ref.ID)
			return ref.ID, true
		}
	}

	snap := fc.LayoutSnapshot(parentSID)
	if sideSID != "" {
		if ref, ok := b.findSideChatTabByChild(snap, sideSID); ok && fc.RevealOrFocusTab(ref.ID) {
			b.SyncVisibleSideChatTab(ref.ID, sideSID)
			return ref.ID, true
		}
	}

	if !req.NewTab {
		if emptyTab, ok := b.findUnboundSideChatTab(snap); ok && fc.RevealOrFocusTab(emptyTab.ID) {
			bindAndSync(emptyTab.ID)
			return emptyTab.ID, true
		}
	}

	// 标签 Key 完全由 panel/frame 负责布局去重，侧聊业务不再向 Key 编码或反解子会话 ID。
	ref, ok := fc.Open(panelframe.OpenRequest{
		Kind:      statewf.PanelSideChat,
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: parentSID},
		Multiple:  true,
		OpenPanel: true,
	})
	if !ok {
		return 0, false
	}
	bindAndSync(ref.ID)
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

func (b *Bridge) findSideChatTabByChild(snap panelframe.LayoutSnapshot, childSessionID string) (statewf.PanelTabRef, bool) {
	sh := b.deps.SideChatHost
	kindStr := string(statewf.PanelSideChat)
	for _, ref := range snap.Tabs {
		if ref.Kind == kindStr && panelsidechat.BoundChildSessionID(sh, ref.ID) == childSessionID {
			return ref, true
		}
	}
	for _, ref := range snap.Detached {
		if ref.Kind == kindStr && panelsidechat.BoundChildSessionID(sh, ref.ID) == childSessionID {
			return ref, true
		}
	}
	return statewf.PanelTabRef{}, false
}

func (b *Bridge) findUnboundSideChatTab(snap panelframe.LayoutSnapshot) (statewf.PanelTabRef, bool) {
	sh := b.deps.SideChatHost
	kindStr := string(statewf.PanelSideChat)
	var chosen statewf.PanelTabRef
	for _, ref := range snap.Tabs {
		if ref.Kind != kindStr {
			continue
		}
		if panelsidechat.BoundChildSessionID(sh, ref.ID) != "" {
			continue
		}
		if chosen.ID == 0 || ref.ID == snap.ActiveTabID {
			chosen = ref
		}
	}
	return chosen, chosen.ID > 0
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
	b.Service.RestorePendingReports("")
	if b.sideChat != nil {
		b.sideChat.ReconcileStartupTasks(b.lifeCtx())
	}

	unsubTasks := func() {}
	if fc := b.frameCtrl(); fc != nil && b.deps.SubagentTabs != nil {
		unsubTasks = turnhost.AttachSubagentAutoRevealListener(
			b.deps.App, b.deps.App.RT, fc, b.deps.SubagentTabs,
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
	if b == nil {
		return
	}
	if b.spawn != nil {
		b.spawn.OnSessionTruncated(sid, removedToolCallIDs)
	}
	if b.sideChat != nil {
		b.sideChat.OnSessionTruncated(ctx, sid, parentID, childID, isSideChat, removedToolCallIDs)
	}
}

// RestoreOffersOnUI 须在 UI 主线程调用：会话刚加载时，历史里有还没收到答复的询问才去核对，避免每次打开会话都整份重读。
func (b *Bridge) RestoreOffersOnUI(sessionID string) {
	if b == nil || b.spawn == nil || b.deps.App == nil {
		return
	}
	view := b.deps.App.Views[strings.TrimSpace(sessionID)]
	if view == nil {
		return
	}
	waiting := []byte(`"` + string(collabdata.ProposalOfferWaiting) + `"`)
	for _, m := range view.Messages {
		if m != nil && slices.ContainsFunc(m.ToolCalls, func(tc *statetranscript.ToolCallEntry) bool {
			return tc != nil && bytes.Contains(tc.Details, waiting)
		}) {
			b.spawn.RestoreOffers(sessionID)
			return
		}
	}
}
