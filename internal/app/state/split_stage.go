// split_stage.go 维护主舞台双会话分屏控制器状态联动、列宽缓存（ChatSplitState）及 App 级布局导航读写入口（主线程独占零锁）。
package state

import (
	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
)

// ChatSplitState 跟踪当前帧对话列净宽与双会话分屏内存态占比。
type ChatSplitState struct {
	// stageW/stageH 是当前帧对话主区的实际布局宽高（扣除侧栏、顶栏、堆叠面板与停靠区后的净尺寸），
	// 让消息流、欢迎页与输入框首帧即拿到准确尺寸，不必滞后一帧读 Bounds()。
	stageW float32
	stageH float32
	// LiveStageH 返回当前帧响应式的对话舞台净高（由 BuildMainStageLayout 绑定并配合 LiveStageHGen 清理），
	// 供欢迎页在拖面板、调窗高、拖窗角与并排↔堆叠切换首帧即读到精确高度。
	LiveStageH    func() float32
	LiveStageHGen uint64
	// Share 记录当前内存态分屏左屏占比（仅用于同帧布局签名检测，不持久化落盘）。
	Share float32
	// LastStageW 记录最近一次分屏舞台布局测得的净宽，供跨子域在窄屏退化时判定双屏是否实际可见。
	LastStageW float32
}

// StageW 返回当前帧对话主区净宽（主线程只读）。
func (s *ChatSplitState) StageW() float32 {
	if s == nil {
		return 0
	}
	return s.stageW
}

// StageH 返回当前帧对话主区净高（主线程只读）。
func (s *ChatSplitState) StageH() float32 {
	if s == nil {
		return 0
	}
	return s.stageH
}

// SetStageSize 在主线程同步更新当前帧对话主区净宽与净高。
func (s *ChatSplitState) SetStageSize(w, h float32) {
	if s == nil {
		return
	}
	s.stageW = w
	s.stageH = h
}

// SetStageWidth 在主线程更新当前帧对话主区净宽。
func (s *ChatSplitState) SetStageWidth(w float32) {
	if s == nil {
		return
	}
	s.stageW = w
}

// SetStageHeight 在主线程更新当前帧对话主区净高。
func (s *ChatSplitState) SetStageHeight(h float32) {
	if s == nil {
		return
	}
	s.stageH = h
}

// SplitDraftSnapshot 记录单/双屏形态切换前的可见窗格与对应会话绑定，供切换后按目标窗格精准迁回草稿。
type SplitDraftSnapshot struct {
	WasSplit        bool
	PrevPrimaryID   string
	PrevSecondaryID string
}

// EnsureSplitStage 惰性初始化并返回挂在状态内核上的主舞台双会话分屏控制器。
func (a *App) EnsureSplitStage() *pane.SplitController {
	if a == nil {
		return nil
	}
	if a.SplitStage == nil {
		share := a.ChatSplit.Share
		if share <= 0 {
			share = pane.SplitDefaultShare
		}
		a.SplitStage = pane.NewSplitController(share)
	}
	if a.ChatSplit.Share <= 0 {
		a.ChatSplit.Share = a.SplitStage.Share()
	}
	return a.SplitStage
}

// IsSplitViewEnabled 报告用户当前是否在常规设置中启用了内建双会话分屏能力。
func (a *App) IsSplitViewEnabled() bool {
	return a != nil && a.Prefs.IsSplitViewEnabled()
}

// IsSplitStageActive 报告主舞台双会话分屏当前是否处于激活接管态（含窄屏临时退化保活期）。
func (a *App) IsSplitStageActive() bool {
	return a != nil && a.SplitStage != nil && a.SplitStage.Active() && a.Prefs.IsSplitViewEnabled()
}

// IsSplitVisibleNow 报告双会话分屏在最近已知窗口与舞台尺寸下是否实际并排渲染双屏。
func (a *App) IsSplitVisibleNow() bool {
	if !a.IsSplitStageActive() {
		return false
	}
	winW := a.MainWindow().LastWinW
	if winW <= 0 {
		winW = pane.SplitCompactMaxWidth
	}
	stageW := a.ChatSplit.LastStageW
	if stageW <= 0 {
		stageW = pane.MinSplitStageWidth
	}
	return a.SplitStage.ComputeLayout(a.CurrentID, winW, stageW).SplitRendered
}

// IsSplitStageRendered 报告在给定窗口与舞台宽度下当前帧是否实际并排渲染双屏（未因窄窗退化）。
func (a *App) IsSplitStageRendered(winW, stageW float32) bool {
	if !a.IsSplitStageActive() {
		return false
	}
	if winW <= 0 {
		winW = stageW
	}
	return a.SplitStage.ComputeLayout(a.CurrentID, winW, stageW).SplitRendered
}

// ActiveStageSessionID 返回双会话分屏激活时主舞台当前聚焦的会话 ID；未处于分屏接管态时返回空串。
func (a *App) ActiveStageSessionID() string {
	if !a.IsSplitStageActive() {
		return ""
	}
	return a.CurrentID
}

// VisibleStageSessionIDs 返回双会话分屏激活时屏上实际可见的非空会话 ID（窄屏退化单屏时仅返回焦点会话；未激活返回 nil）。
func (a *App) VisibleStageSessionIDs() []string {
	if !a.IsSplitStageActive() {
		return nil
	}
	if !a.IsSplitVisibleNow() {
		if a.CurrentID == "" {
			return nil
		}
		return []string{a.CurrentID}
	}
	return a.SplitStage.VisibleSessionIDs(a.CurrentID)
}

// SetSplitShare 更新主舞台分屏内存比例并同步回 ChatSplit.Share，返回归一化后的实际比例。
func (a *App) SetSplitShare(share float32) float32 {
	if a == nil {
		return pane.SplitDefaultShare
	}
	norm := a.EnsureSplitStage().SetShare(share)
	a.ChatSplit.Share = norm
	a.SyncStageNav()
	return norm
}

// SyncSplitPanesFromController 将 SplitStage 当前左右会话绑定同步回 Composer.Panes，保持主副窗格槽位与焦点一致。
func (a *App) SyncSplitPanesFromController(focusedID string) {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr == nil {
		return
	}
	st := a.EnsureSplitStage().State()
	if !st.Active {
		if mgr.IsSplit() {
			if mgr.ActiveID == pane.SecondaryID {
				mgr.ClosePane(pane.PrimaryID)
			} else {
				mgr.ClosePane(pane.SecondaryID)
			}
			a.MainWindow().DisposePane(pane.SecondaryID)
			a.ForgetPlanCardState(pane.SecondaryID)
		}
		if mgr.Primary != nil {
			mgr.Primary.SessionID = focusedID
			mgr.ActiveID = mgr.Primary.ID
		}
		a.RT.setCurrentSessionID(focusedID)
		return
	}

	if mgr.Secondary == nil {
		mgr.Secondary = pane.NewChatPaneWithComposer(pane.SecondaryID, pane.ModeFull, pane.PaneSplit, pane.NewComposerUIState())
	} else {
		mgr.Secondary.Kind = pane.PaneSplit
		mgr.Secondary.EnsureComposer()
	}
	if st.OtherSide == pane.SplitSideLeft {
		mgr.Primary.SessionID = st.OtherSessionID
		mgr.Secondary.SessionID = focusedID
		mgr.SetActive(pane.SecondaryID)
	} else {
		mgr.Primary.SessionID = focusedID
		mgr.Secondary.SessionID = st.OtherSessionID
		mgr.SetActive(pane.PrimaryID)
	}
	a.RT.setCurrentSessionID(focusedID)
}

// CaptureSplitDraftSnapshot 在单/双屏形态切换前保存可见窗格草稿；discardSessionID 非空时放弃该已删会话的草稿。
func (a *App) CaptureSplitDraftSnapshot(discardSessionID string) SplitDraftSnapshot {
	if a == nil {
		return SplitDraftSnapshot{}
	}
	mgr := a.EnsurePanes()
	snap := SplitDraftSnapshot{
		WasSplit: mgr.IsSplit(),
	}
	if mgr.Primary != nil {
		snap.PrevPrimaryID = mgr.Primary.SessionID
	}
	if mgr.Secondary != nil {
		snap.PrevSecondaryID = mgr.Secondary.SessionID
	}
	for _, cp := range []*pane.ChatPane{mgr.Primary, mgr.Secondary} {
		if cp == nil || (discardSessionID != "" && cp.SessionID == discardSessionID) {
			continue
		}
		a.SavePaneDraft(cp)
	}
	return snap
}

// RestoreSplitDraftsAfterTransition 按形态切换结果将草稿迁入目标窗格，同会话原地切焦不覆盖活输入框状态。
func (a *App) RestoreSplitDraftsAfterTransition(snap SplitDraftSnapshot) {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if !mgr.IsSplit() {
		if a.CurrentID != snap.PrevPrimaryID {
			a.RestorePaneDraft(mgr.Primary)
		}
		return
	}
	if mgr.Primary.SessionID != snap.PrevPrimaryID {
		a.RestorePaneDraft(mgr.Primary)
	}
	if !snap.WasSplit || mgr.Secondary.SessionID != snap.PrevSecondaryID {
		a.RestorePaneDraft(mgr.Secondary)
	}
}

// CollapseSplitToActiveSinglePane 保留当前激活会话与双屏草稿并安全收拢回单屏，重置分屏控制器与内存比例。
func (a *App) CollapseSplitToActiveSinglePane() {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr != nil {
		snap := a.CaptureSplitDraftSnapshot("")
		if mgr.IsSplit() {
			if mgr.ActiveID == pane.SecondaryID {
				mgr.ClosePane(pane.PrimaryID)
			} else {
				mgr.ClosePane(pane.SecondaryID)
			}
			a.MainWindow().DisposePane(pane.SecondaryID)
			a.ForgetPlanCardState(pane.SecondaryID)
		}
		if mgr.Primary != nil {
			mgr.Primary.SessionID = a.CurrentID
			mgr.ActiveID = mgr.Primary.ID
		}
		a.RestoreSplitDraftsAfterTransition(snap)
	}
	if a.SplitStage != nil {
		a.SplitStage.Reset()
	}
	a.ChatSplit.Share = pane.SplitDefaultShare
	a.ChatSplit.LastStageW = 0
}

// HandleSplitSessionRemovalQuiet 在会话被删除或归档时静默同步双会话分屏状态并保护剩余会话草稿，
// 不主动推送 StageNav，供归档/删除复合事务与会话重置合并为单次原子提交。
func (a *App) HandleSplitSessionRemovalQuiet(removedID string, archived bool) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() || removedID == "" {
		return false, false
	}
	curID := a.CurrentID
	if curID != removedID {
		if active := a.Composer.Panes.Active(); active != nil && active.SessionID == removedID {
			curID = removedID
		}
	}
	res := a.SplitStage.OnSessionRemoved(curID, removedID, archived, false)
	switch res.Action {
	case pane.SplitActionCollapse:
		discardSessionID := removedID
		if archived {
			discardSessionID = ""
		}
		snap := a.CaptureSplitDraftSnapshot(discardSessionID)
		a.ChatSplit.Share = a.SplitStage.Share()
		a.ChatSplit.LastStageW = 0
		a.SyncSplitPanesFromController(a.CurrentID)
		a.RestoreSplitDraftsAfterTransition(snap)
		return true, true
	case pane.SplitActionClearFocused:
		if mgr := a.EnsurePanes(); mgr != nil {
			if active := mgr.Active(); active != nil {
				if active.SessionID == "" {
					return false, false
				}
				active.SessionID = ""
			}
		}
		return true, false
	default:
		return false, false
	}
}

// HandleSplitSessionRemoval 在会话被删除或归档时同步双会话分屏状态并保护剩余会话草稿，返回是否发生变化与是否收起分屏。
func (a *App) HandleSplitSessionRemoval(removedID string, archived bool) (changed bool, collapsed bool) {
	changed, collapsed = a.HandleSplitSessionRemovalQuiet(removedID, archived)
	if changed {
		a.SyncStageNav()
	}
	return changed, collapsed
}

// SyncSplitOnPaneFocusChangedQuiet 在宿主切焦或打开另一屏会话时静默同步分屏控制器与窗格草稿，
// 不主动推送 StageNav，供 focusPane 阶段 1 在单次原子提交前消除 CurrentID == OtherSessionID 半提交态。
func (a *App) SyncSplitOnPaneFocusChangedQuiet(sessionID string) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() || sessionID == "" {
		return false, false
	}
	st := a.SplitStage.State()
	if sessionID != st.OtherSessionID {
		a.SyncSplitPanesFromController(a.CurrentID)
		return true, false
	}
	// 宿主（如 openSession / FocusPane）切到了另一屏会话：从另一窗格读取原焦点会话并原子同步控制器，幂等防重复对调。
	snap := a.CaptureSplitDraftSnapshot("")
	prevFocused := a.otherSplitPaneSession(sessionID)
	res := a.SplitStage.SelectSession(prevFocused, sessionID)
	collapsed = res.Action == pane.SplitActionCollapse
	if collapsed {
		a.ChatSplit.Share = a.SplitStage.Share()
		a.ChatSplit.LastStageW = 0
	}
	a.SyncSplitPanesFromController(a.CurrentID)
	a.RestoreSplitDraftsAfterTransition(snap)
	return true, collapsed
}

// SyncSplitOnPaneFocusChanged 在宿主外部切焦或打开另一屏会话时原子同步分屏控制器与窗格草稿。
func (a *App) SyncSplitOnPaneFocusChanged(sessionID string) (changed bool, collapsed bool) {
	changed, collapsed = a.SyncSplitOnPaneFocusChangedQuiet(sessionID)
	if changed {
		a.SyncStageNav()
	}
	return changed, collapsed
}

// SyncSplitOnSessionOpened 在宿主打开新会话或从空白页切离收起分屏后同步 SplitStage 与窗格绑定。
func (a *App) SyncSplitOnSessionOpened(sessionID string) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() {
		return false, false
	}
	if !a.Composer.Panes.IsSplit() {
		a.SplitStage.Reset()
		a.ChatSplit.Share = pane.SplitDefaultShare
		a.ChatSplit.LastStageW = 0
		a.SyncStageNav()
		return true, true
	}
	return a.SyncSplitOnPaneFocusChanged(sessionID)
}

func (a *App) otherSplitPaneSession(focusedID string) string {
	if a == nil {
		return ""
	}
	if a.Composer.Panes.Primary != nil && a.Composer.Panes.Primary.SessionID != focusedID {
		return a.Composer.Panes.Primary.SessionID
	}
	if a.Composer.Panes.Secondary != nil && a.Composer.Panes.Secondary.SessionID != focusedID {
		return a.Composer.Panes.Secondary.SessionID
	}
	return ""
}

// CaptureStageNavSnapshot 采集当前主舞台路由、双分屏拓扑、导航历史、草稿世代与面板摘要的纯标量快照（非追踪读）。
func (a *App) CaptureStageNavSnapshot() statenav.StageNavSnapshot {
	if a == nil {
		return statenav.StageNavSnapshot{}
	}
	mainWin := a.MainWindow()
	splitEnabled := ui.Untrack(a.Prefs.IsSplitViewEnabled)
	splitActive := splitEnabled && a.SplitStage != nil && a.SplitStage.Active()
	var splitShare float32
	if a.SplitStage != nil {
		splitShare = a.SplitStage.Share()
	} else {
		splitShare = a.ChatSplit.Share
	}
	primarySID, secondarySID, activePaneID := a.CurrentID, "", ""
	if p := a.Composer.Panes.Primary; p != nil {
		if splitActive {
			primarySID = p.SessionID
		}
		activePaneID = p.ID
	}
	if splitActive {
		if sec := a.Composer.Panes.Secondary; sec != nil {
			secondarySID = sec.SessionID
		}
	}
	if act := a.Composer.Panes.Active(); act != nil {
		activePaneID = act.ID
	}
	scopeKey := ""
	if sc := a.PanelScope(); sc != nil {
		scopeKey = sc.Key
	}
	snap := statenav.StageNavSnapshot{
		InExtensions:      a.AgentRuntime.SidebarNav.IsExtensions(),
		RailPageID:        mainWin.ActivePluginRailPage,
		RailPanelScopeKey: scopeKey,
		CurrentID:         a.CurrentID,
		PrimarySID:        primarySID,
		SecondarySID:      secondarySID,
		ActivePaneID:      activePaneID,
		SplitEnabled:      splitEnabled,
		SplitActive:       splitActive,
		SplitShare:        splitShare,
		HistoryIdx:        a.historyIdx,
		HistoryLen:        len(a.history),
		HasDraft:          a.draft != nil,
	}
	if mainWin.Layout != nil {
		snap = mainWin.Layout.ApplyCachedMeta(snap)
	}
	return snap
}

// LayoutSignals 惰性返回主窗口布局域细粒度信号集合。
func (a *App) LayoutSignals() *statenav.WindowLayoutSignals {
	if a == nil {
		return nil
	}
	mainWin := a.MainWindow()
	if mainWin.Layout == nil {
		mainWin.Layout = statenav.NewWindowLayoutSignals(a.CaptureStageNavSnapshot(), a.SidebarOpen)
	}
	return mainWin.Layout
}

// WatchStageNav 响应式订阅主舞台纯标量导航快照。
func (a *App) WatchStageNav() statenav.StageNavSnapshot {
	if l := a.LayoutSignals(); l != nil {
		return l.StageNav.Get()
	}
	return statenav.StageNavSnapshot{}
}

// SyncStageNav 重新采集当前状态并差量推送 StageNav 快照信号。
func (a *App) SyncStageNav() bool {
	if a == nil {
		return false
	}
	changed := a.LayoutSignals().CommitStageNav(a.CaptureStageNavSnapshot())
	if changed {
		a.SyncRunningStreamVisibility()
	}
	return changed
}

// SetStageNavPanelSummaryQuiet 静默写入 StageNav 记忆的面板摘要而不触发信号，供三阶段提交在阶段 1 使用。
func (a *App) SetStageNavPanelSummaryQuiet(sessionID string, open, maximized bool) {
	if a == nil {
		return
	}
	a.LayoutSignals().SetPanelSummaryQuiet(sessionID, open, maximized)
}

// SyncStageNavPanelSummary 更新 StageNav 中的面板归属会话、开合态与最大化摘要。
func (a *App) SyncStageNavPanelSummary(sessionID string, open, maximized bool) bool {
	if a == nil {
		return false
	}
	return a.LayoutSignals().SyncPanelSummary(sessionID, open, maximized)
}

// WatchSidebarOpen 响应式订阅主窗口侧栏展开态。
func (a *App) WatchSidebarOpen() bool {
	if l := a.LayoutSignals(); l != nil {
		return l.SidebarOpen.Get()
	}
	return false
}

// SetSidebarOpen 在主线程更新主窗口侧栏展开态并差量同步原生信号。
func (a *App) SetSidebarOpen(open bool) {
	if a == nil {
		return
	}
	a.SidebarOpen = open
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.SetSidebarOpen(open)
	}
}

// WatchSidebarWidthRev 响应式订阅侧栏宽度变更修订号。
func (a *App) WatchSidebarWidthRev() uint64 {
	if l := a.LayoutSignals(); l != nil {
		return l.SidebarWidthRev.Get()
	}
	return 0
}

// BumpSidebarWidth 递增侧栏宽度变更修订号。
func (a *App) BumpSidebarWidth() {
	if a == nil {
		return
	}
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.BumpSidebarWidth()
	}
}

// WatchPanelGeomRev 响应式订阅右侧面板几何修订号。
func (a *App) WatchPanelGeomRev() uint64 {
	if l := a.LayoutSignals(); l != nil {
		return l.PanelGeomRev.Get()
	}
	return 0
}

// BumpPanelGeom 递增右侧面板几何修订号。
func (a *App) BumpPanelGeom() {
	if a == nil {
		return
	}
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.BumpPanelGeom()
	}
}

// BumpNavEpoch 递增主舞台导航世代号并同步 StageNav。
func (a *App) BumpNavEpoch() {
	if a == nil {
		return
	}
	l := a.LayoutSignals()
	l.NextNavEpoch()
	l.CommitStageNav(a.CaptureStageNavSnapshot())
}
