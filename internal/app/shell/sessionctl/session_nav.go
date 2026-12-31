// session_nav.go 负责双分屏焦点对调与收起、会话切换三阶段提交、历史前后导航与 SQLite 权威列表重读。
package sessionctl

import (
	"context"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
)

// ReloadSessions 按写队列顺序重读权威会话列表，复核请求代际、错误、选择修订与列表修订后发布。
func (s *Controller) ReloadSessions() {
	a := s.App
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	s.reloadGeneration++
	generation := s.reloadGeneration
	selectionRev := s.selectionRevision
	listRev := a.SessionListRevision()
	rt, store := a.RT, a.RT.Data.Store
	// 列表、选择与删除共用串行写队列，重读必须位于前序写操作之后并复核主线程快照修订号。
	if rt.Data.DBWriter == nil || !rt.Data.DBWriter.Submit(func() {
		deleteRev := store.DeleteRevision()
		list, err := store.List(context.Background())
		rt.Dispatch(func() {
			if generation != s.reloadGeneration {
				return
			}
			if err != nil {
				a.SetErrorText(err.Error())
				a.BumpChatBanner()
				return
			}
			if selectionRev != s.selectionRevision || listRev != a.SessionListRevision() || deleteRev != store.DeleteRevision() {
				// 读取期间发生了选择、列表变更或后台删除，丢弃旧快照，重读最新列表。
				s.ReloadSessions()
				return
			}
			a.ReplaceSessionList(list)
			deskwin.NotifyPopoutWindowsWithHost(a, s.DeskWin)
		})
	}) {
		a.SetErrorText(context.Canceled.Error())
		a.BumpChatBanner()
	}
}

func (s *Controller) publishSessionMetaEvent(kind, sessionID, paneID string) {
	if s == nil || sessionID == "" {
		return
	}
	s.PublishSessionLifecycle(kind, sessionID, paneID)
}

func (s *Controller) tryFocusOtherSplitPane(sessionID string) bool {
	a := s.App
	if !a.Composer.Panes.IsSplit() || sessionID == "" {
		return false
	}
	other := a.Composer.Panes.PaneForSession(sessionID)
	active := a.Composer.Panes.Active()
	if other == nil || (active != nil && other.ID == active.ID) {
		return false
	}
	s.focusPane(other, true)
	return true
}

// FocusPane 在双分屏下将焦点原地切到已打开目标会话的另一窗格，同步面板状态并发布 session.focus_changed 事件。
func (s *Controller) FocusPane(target *pane.ChatPane) {
	s.focusPane(target, false)
}

func (s *Controller) focusPane(target *pane.ChatPane, leaveStandalone bool) {
	a := s.App
	if target == nil || !a.Composer.Panes.IsSplit() || a.IsActivePane(target) || a.Composer.Panes.PaneByID(target.ID) != target {
		return
	}
	sessionID := target.SessionID
	ps := a.ActivePaneScope()
	keepFocus := ps != nil && ps.ComposerFocusedLast
	prevPanelOpen := s.IsPanelOpen != nil && s.IsPanelOpen()
	s.SaveCurrentDraft()
	if s.PersistPanelScope != nil {
		s.PersistPanelScope(a.PanelSessionID())
	}
	// 阶段 1：静默退出独立页（按需）、切换激活窗格、提交会话身份、同步分屏控制器与面板作用域。
	if leaveStandalone {
		sessionops.PrepareSessionSwitchQuiet(a, sessionID)
	}
	a.Composer.Panes.SetActive(target.ID)
	a.CommitActiveSession(sessionID)
	// 先于阶段 2 同步分屏控制器焦点侧，杜绝 StageNav 触发布局计算时出现 CurrentID == OtherSessionID 的半提交态。
	a.SyncSplitOnPaneFocusChangedQuiet(sessionID)
	if s.ActivatePanelScope != nil {
		s.ActivatePanelScope(sessionID)
	}
	if s.PreserveSplitPanelOpenState != nil {
		s.PreserveSplitPanelOpenState(prevPanelOpen, false)
	}
	// 阶段 2：单次原子提交 StageNavSnapshot，杜绝半提交态触发几何或动画重算。
	a.SyncStageNav()
	// 阶段 3：后置几何同步、开放面板刷新、工作区与生命周期事件及跨域通知。
	if s.SyncStageGeometry != nil {
		s.SyncStageGeometry()
	}
	if s.SyncOpenPanels != nil {
		s.SyncOpenPanels(false)
	}
	if keepFocus {
		target.Composer.PendingFocus = true
	}
	a.SyncSessionModelAndEffortOnSwitch()
	sidebarproj.OnWorkspaceChanged(a, s.SidebarProj)
	if s.OnSplitPaneFocusChanged != nil {
		s.OnSplitPaneFocusChanged(sessionID)
	} else {
		a.SyncSplitOnPaneFocusChanged(sessionID)
	}
	s.publishSessionMetaEvent(string(pluginapi.EventSessionFocusChanged), sessionID, target.ID)
	if leaveStandalone {
		a.PluginsSignals().BumpUIMount()
		a.SidebarSignals().BumpShortcuts()
	}
	notifySessionNavDomains(a)
}

func (s *Controller) commitSessionSwitch(prevID, sessionID string, keepFocus bool) {
	a := s.App
	prevPanelOpen := s.IsPanelOpen != nil && s.IsPanelOpen()
	inSplit := a.Composer.Panes.IsSplit()
	s.SaveCurrentDraft()
	if s.PersistPanelScope != nil {
		s.PersistPanelScope(a.PanelSessionID())
	}
	active := a.ActivePane()
	// 阶段 1：静默退出扩展页与插件独立页、更新窗格会话绑定与面板作用域，不触发中途重算。
	sessionops.PrepareSessionSwitchQuiet(a, sessionID)
	active.SessionID = sessionID
	a.CommitActiveSession(sessionID)
	if s.ActivatePanelScope != nil {
		s.ActivatePanelScope(sessionID)
	}
	if inSplit && s.PreserveSplitPanelOpenState != nil {
		s.PreserveSplitPanelOpenState(prevPanelOpen, false)
	}
	// 阶段 2：单次原子提交 StageNavSnapshot，确保舞台与面板开关在同帧一致跃迁。
	a.SyncStageNav()
	// 阶段 3：后置轮次递增、几何同步、草稿恢复、会话水合与跨域通知。
	active.BumpSessionEpoch()
	if s.SyncStageGeometry != nil {
		s.SyncStageGeometry()
	}
	s.RestoreDraft()
	if keepFocus {
		active.EnsureComposer().PendingFocus = true
	}
	s.ShowSession(sessionID)
	// 仅在接入持久化会话库时淘汰超限冷视图，确保再次打开时可从 SQLite 完整水合。
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		a.EvictColdSessionViews(state.MaxColdSessionViews)
	}
	a.SyncSessionModelAndEffortOnSwitch()
	sidebarproj.OnWorkspaceChanged(a, s.SidebarProj)
	if prevID != sessionID {
		s.publishSessionMetaEvent(string(pluginapi.EventSessionClosed), prevID, "")
		s.publishSessionMetaEvent(string(pluginapi.EventSessionOpened), sessionID, "")
		if s.OnSplitSessionOpened != nil {
			s.OnSplitSessionOpened(sessionID)
		} else {
			a.SyncSplitOnSessionOpened(sessionID)
		}
	}
	a.PluginsSignals().BumpUIMount()
	a.SidebarSignals().BumpShortcuts()
	notifySessionNavDomains(a)
}

// OpenLooseNewChat 清空当前项目选中态并进入无项目新对话，避免顶部「新对话」与 ⌘N 被先前项目或临时模型粘住。
func (s *Controller) OpenLooseNewChat() {
	a := s.App
	if a.Prefs.SelectedProjectID() == "" {
		a.ResetDraftModelSelection()
		s.OpenSession("")
		return
	}
	a.SelectDraftProject("")
	a.SavePreferences()
	s.DiscardDraft()
	if a.CurrentID != "" {
		s.OpenSession("")
		return
	}
	sessionops.PrepareSessionSwitch(a, "")
	s.ShowSession("")
	sidebarproj.OnWorkspaceChanged(a, s.SidebarProj)
	a.SidebarSignals().BumpSessions()
	a.Workspace.BumpWorkspace()
	a.ActivePane().EnsureComposer().ComposerSignals().BumpDraft()
	a.SyncStageNav()
	if draft := a.DraftView(); draft != nil {
		a.ViewSignal("", draft).BumpLifecycle()
	}
}

// OpenSession 换到 sessionID 这个会话，"" 是新对话；隐藏子会话自动折回顶层父会话，后退、前进、草稿、双分屏焦点与面板状态跟着走。
func (s *Controller) OpenSession(sessionID string) {
	a := s.App
	if sessionID != "" {
		if sum, ok := a.FindSession(sessionID); ok && sessionops.IsHiddenSubsession(sum) &&
			sum.SessionKind() == session.SessionKindStandalone && s.OpenHiddenSession != nil &&
			s.OpenHiddenSession(sessionID) {
			return
		}
	}
	sessionID, ok := sessionops.ResolveMainStageSessionID(a, sessionID)
	if !ok || a.SessionList.PendingDeletes[sessionID] {
		return
	}
	if sessionID != "" {
		sidebarsess.ExpandParentForSession(a, sessionID)
		sidebarsess.MarkSessionViewed(a, s.SidebarSess, sessionID)
	}
	if a.CurrentID == sessionID {
		sessionops.PrepareSessionSwitch(a, sessionID)
		if sessionID == "" {
			a.ActivePane().EnsureComposer().PendingFocus = true
		}
		return
	}
	if s.tryFocusOtherSplitPane(sessionID) {
		return
	}
	// 当前激活分屏为空白页且切往两屏之外的会话时，先保存当前空白草稿再自动收起分屏回到单屏打开。
	if a.Composer.Panes.IsSplit() && a.CurrentID == "" {
		s.SaveCurrentDraft()
		a.Composer.Panes.ClosePane(a.Composer.Panes.OtherPaneID(a.Composer.Panes.ActiveID))
		a.MainWindow().DisposePane(pane.SecondaryID)
	}
	prevID := a.CurrentID
	ps := a.ActivePaneScope()
	keepFocus := sessionID == "" || (ps != nil && ps.ComposerFocusedLast)
	a.PushHistory(sessionID)
	s.commitSessionSwitch(prevID, sessionID, keepFocus)
}

// StepHistory 沿浏览历史前进或后退一步。
func (s *Controller) StepHistory(delta int) {
	a := s.App
	targetID, ok := a.StepHistory(delta)
	if !ok {
		return
	}
	if targetID != "" {
		sidebarsess.ExpandParentForSession(a, targetID)
		sidebarsess.MarkSessionViewed(a, s.SidebarSess, targetID)
	}
	if s.tryFocusOtherSplitPane(targetID) {
		return
	}
	ps := a.ActivePaneScope()
	s.commitSessionSwitch(a.CurrentID, targetID, targetID == "" || (ps != nil && ps.ComposerFocusedLast))
}
