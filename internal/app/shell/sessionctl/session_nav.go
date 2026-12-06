// session_nav.go 负责会话标题栏控件、双分屏焦点对调与收起、历史前后导航与 SQLite 会话异步加载。
package sessionctl

import (
	"context"
	"log"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildChatTitleControl 画主窗顶行对话标题与「更多」菜单按钮。
func (s *Controller) BuildChatTitleControl(c *ui.Context, p theme.Palette) {
	s.BuildChatTitleControlForPane(c, p, s.App.CurrentID, nil)
}

// BuildChatTitleControlForPane 为指定会话与窗格画顶行标题与「更多」会话菜单（单屏、双分屏与独立窗共用）。
func (s *Controller) BuildChatTitleControlForPane(c *ui.Context, p theme.Palette, sessionID string, cp *state.ChatPane) {
	a := s.App
	m := locales.In(c.Locale())
	if sessionID != "" {
		ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
	}
	ui.Text(c, s.SessionTitleOrFallback(sessionID, m)).FontSize(a.Prefs.FontSizeValue()).FontWeight(400).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
	if sessionID == "" {
		return
	}
	isPopout := cp != nil && cp.IsPopout()
	handle := &a.ChatTitleMenuHandle
	btnKey := "chat-title-menu"
	if cp != nil {
		handle = &cp.TitleMenuHandle
		if cp.ID != "" {
			btnKey = "chat-title-menu-" + cp.ID
		}
	}
	menuOpen := a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID && a.SessionList.Menu.BelowAnchor &&
		(!isPopout || a.Overlays.AnchorPaneID == cp.ID) && (isPopout || !a.IsPopoutPaneID(a.Overlays.AnchorPaneID))
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key: btnKey, Icon: icons.MoreHorizontal,
		Label: m.SidebarSessionActions(), Tooltip: m.SidebarSessionActions(), NoTooltip: menuOpen,
		Size: 28, IconSize: 15, Radius: p.RBtn,
		Active: menuOpen, Expanded: menuOpen, HasExpanded: true, Handle: handle,
		OnClick: func() {
			if menuOpen {
				a.CloseSessionMenu()
				a.ClearAnchorPane()
				return
			}
			sidebarsess.OpenSessionMenuBelowAnchor(a, sessionID)
			if isPopout {
				a.SetAnchorPane(cp)
			} else {
				a.ClearAnchorPane()
			}
		},
	})
}

// PrepareSessionSwitch 在切换会话前清理跨会话瞬态弹窗与审批上下文。
func (s *Controller) PrepareSessionSwitch(sessionID string) {
	sessionops.PrepareSessionSwitch(s.App, sessionID)
}

// ReloadSessions 从 SQLite 重读侧栏会话列表。
func (s *Controller) ReloadSessions() {
	sessionops.ReloadSessions(s.App)
}

func (s *Controller) publishSessionMetaEvent(kind stateplugins.SessionEventKind, sessionID, paneID string) {
	a := s.App
	if a.RT == nil || a.RT.Plugins == nil || sessionID == "" {
		return
	}
	ev := stateplugins.SessionEvent{
		Kind:      kind,
		SessionID: sessionID,
		PaneID:    paneID,
		CWD:       a.SessionCWD(sessionID),
	}
	if sum, ok := a.FindSession(sessionID); ok {
		ev.ParentID = sum.ParentID()
		ev.ProjectID = sum.ProjectID
	}
	a.RT.Plugins.PublishEvent(ev)
}

func (s *Controller) otherSplitPaneFor(sessionID string) *pane.ChatPane {
	a := s.App
	if !a.Composer.Panes.IsSplit() || sessionID == "" {
		return nil
	}
	other := a.Composer.Panes.PaneForSession(sessionID)
	active := a.Composer.Panes.Active()
	if other == nil || (active != nil && other.ID == active.ID) {
		return nil
	}
	return other
}

// focusOtherSplitPane 在双分屏下将焦点原地切到已打开目标会话的另一窗格，同步面板状态并发布 pane.focus_changed 事件。
func (s *Controller) focusOtherSplitPane(target *pane.ChatPane, sessionID string) {
	a := s.App
	keepFocus := a.Overlays.ComposerFocusedLast
	prevPanelOpen := a.Panels.PanelOpen
	s.SaveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(a)
	a.Composer.Panes.SetActive(target.ID)
	a.CurrentID = sessionID
	if a.RT != nil {
		a.RT.SetCurrentSessionID(sessionID)
	}
	if s.OnSessionChanged != nil {
		s.OnSessionChanged(sessionID)
	}
	deskwin.RestoreSessionPanelState(a, s.DeskWin, sessionID)
	deskwin.PreserveSplitPanelOpenState(a, prevPanelOpen, false)
	if s.SyncOpenPanels != nil {
		s.SyncOpenPanels(false)
	}
	if keepFocus {
		target.Composer.PendingFocus = true
	}
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(a, s.ChatModelMenu)
	sidebarproj.OnWorkspaceChanged(a, s.SidebarProj)
	s.publishSessionMetaEvent(stateplugins.EventPaneFocusChanged, sessionID, target.ID)
}

func (s *Controller) commitSessionSwitch(prevID, sessionID string, keepFocus bool) {
	a := s.App
	prevPanelOpen := a.Panels.PanelOpen
	inSplit := a.Composer.Panes.IsSplit()
	s.SaveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(a)
	a.CurrentID = sessionID
	if a.RT != nil {
		a.RT.SetCurrentSessionID(sessionID)
	}
	if s.OnSessionChanged != nil {
		s.OnSessionChanged(sessionID)
	}
	if inSplit {
		if ap := a.Composer.Panes.Active(); ap != nil {
			ap.SessionID = sessionID
		}
	}
	s.RestoreDraft(sessionID)
	deskwin.RestoreSessionPanelState(a, s.DeskWin, sessionID)
	if inSplit {
		deskwin.PreserveSplitPanelOpenState(a, prevPanelOpen, false)
	}
	if keepFocus {
		dst, _ := s.ActiveDraftStorage()
		dst.PendingFocus = true
	}
	s.ShowSession(sessionID)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(a, s.ChatModelMenu)
	sidebarproj.OnWorkspaceChanged(a, s.SidebarProj)
	if prevID != sessionID {
		s.publishSessionMetaEvent(stateplugins.EventSessionClosed, prevID, "")
		s.publishSessionMetaEvent(stateplugins.EventSessionOpened, sessionID, "")
	}
}

// OpenSession 换到 sessionID 这个会话，"" 是新对话；隐藏子会话自动折回顶层父会话，后退、前进、草稿、双分屏焦点与面板状态跟着走。
func (s *Controller) OpenSession(sessionID string) {
	a := s.App
	sessionID, ok := sessionops.ResolveMainStageSessionID(a, sessionID)
	if !ok {
		return
	}
	s.PrepareSessionSwitch(sessionID)
	if sessionID != "" {
		sidebarsess.ExpandParentForSession(a, sessionID)
		sidebarsess.MarkSessionViewed(a, s.SidebarSess, sessionID)
	}
	if a.CurrentID == sessionID {
		if sessionID == "" {
			dst, _ := s.ActiveDraftStorage()
			dst.PendingFocus = true
		}
		return
	}
	if other := s.otherSplitPaneFor(sessionID); other != nil {
		s.focusOtherSplitPane(other, sessionID)
		return
	}
	// 当前激活分屏为空白页且切往两屏之外的会话时，先保存当前空白草稿再自动收起分屏回到单屏打开。
	if a.Composer.Panes.IsSplit() && a.CurrentID == "" {
		s.SaveCurrentDraft()
		a.Composer.Panes.ClosePane(a.Composer.Panes.OtherPaneID(a.Composer.Panes.ActiveID))
	}
	prevID := a.CurrentID
	keepFocus := sessionID == "" || a.Overlays.ComposerFocusedLast
	if a.HistoryIdx < len(a.History)-1 {
		a.History = a.History[:a.HistoryIdx+1]
	}
	a.History = append(a.History, sessionID)
	a.HistoryIdx = len(a.History) - 1
	s.commitSessionSwitch(prevID, sessionID, keepFocus)
}

// StepHistory 沿浏览历史前进或后退一步。
func (s *Controller) StepHistory(delta int) {
	a := s.App
	next, ok := sidebarsess.HistoryStepTarget(a, delta)
	if !ok {
		return
	}
	targetID := a.History[next]
	s.PrepareSessionSwitch(targetID)
	a.HistoryIdx = next
	if targetID != "" {
		sidebarsess.ExpandParentForSession(a, targetID)
		sidebarsess.MarkSessionViewed(a, s.SidebarSess, targetID)
	}
	if other := s.otherSplitPaneFor(targetID); other != nil {
		s.focusOtherSplitPane(other, targetID)
		return
	}
	s.commitSessionSwitch(a.CurrentID, targetID, targetID == "" || a.Overlays.ComposerFocusedLast)
}

// ShowSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读记录与排队消息。
func (s *Controller) ShowSession(sessionID string) {
	a := s.App
	if sessionID == "" {
		a.Composer.WelcomeShown++
		a.Composer.WelcomeScroll = ui.ScrollState{}
		a.Composer.PendingFocus = true
		return
	}
	if a.Views[sessionID] != nil || a.RT == nil || a.RT.Store == nil {
		return
	}
	view := &state.SessionView{
		Id:            sessionID,
		Loading:       true,
		GroupExpanded: map[string]bool{},
		QnavHovered:   -1,
	}
	a.Views[sessionID] = view
	a.AgentRuntime.Workflow.EnsureInit()
	startPlanRev := a.AgentRuntime.Workflow.PlanModeRev[sessionID]
	rt, store := a.RT, a.RT.Store
	rt.Spawn(func() {
		records, err := store.Records(context.Background(), sessionID)
		var queue []session.QueueItem
		var ctxRec session.ContextRecord
		if err == nil {
			var qErr, cErr error
			queue, qErr = store.ListQueue(context.Background(), sessionID)
			if qErr != nil {
				log.Printf("plume: 读取会话 %s 排队记录失败: %v", sessionID, qErr)
			}
			ctxRec, cErr = store.Context(context.Background(), sessionID)
			if cErr != nil {
				log.Printf("plume: 读取会话 %s 上下文记录失败: %v", sessionID, cErr)
			}
		}
		rt.Dispatch(func() {
			s.applyLoadedSession(sessionID, view, startPlanRev, records, queue, ctxRec, err)
		})
	})
}

func (s *Controller) applyLoadedSession(sessionID string, view *state.SessionView, startPlanRev uint64, records []session.Record, queue []session.QueueItem, ctxRec session.ContextRecord, err error) {
	a := s.App
	view.Loading = false
	if view.Disposed || a.Views[sessionID] != view {
		return
	}
	if err != nil {
		delete(a.Views, sessionID)
		a.ErrorText = err.Error()
		return
	}
	view.CompactionRuns = ctxRec.Runs
	view.ContextEstimate = ctxRec.Estimate
	a.AgentRuntime.Workflow.EnsureInit()
	if a.AgentRuntime.Workflow.PlanModeRev[sessionID] == startPlanRev {
		a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = ctxRec.PlanMode
	}
	if ctxRec.DismissedChoiceCard != "" {
		a.AgentRuntime.Workflow.ChoiceDismissed[sessionID] = ctxRec.DismissedChoiceCard
	}
	if ctxRec.Stop != nil && ctxRec.Stop.Reason != "" && ctxRec.Stop.Reason != session.StopReasonDone {
		cp := *ctxRec.Stop
		view.LastStop = &cp
	} else {
		view.LastStop = nil
	}
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec.Message.Synthetic && rec.Delivery == nil && rec.Peer == nil {
			continue
		}
		if rec.Message.IsToolResultOnly() {
			if n := len(view.Messages); n > 0 {
				for _, rb := range rec.Message.ToolResults() {
					if len(rb.Images) > 0 {
						view.Messages[n-1].ToolImages = append(view.Messages[n-1].ToolImages, rb.Images...)
					}
				}
			}
			continue
		}
		m := sessionops.StoredMessage(a, rec)
		if len(m.ToolCalls) > 0 && i+1 < len(records) && records[i+1].Message.IsToolResultOnly() {
			resByID := map[string]llm.Content{}
			for _, rb := range records[i+1].Message.ToolResults() {
				resByID[rb.ToolUseID] = rb
				if len(rb.Images) > 0 {
					m.ToolImages = append(m.ToolImages, rb.Images...)
				}
			}
			for _, tc := range m.ToolCalls {
				if rb, ok := resByID[tc.Id]; ok {
					tc.Summary, tc.Result, tc.IsError, tc.Status = rb.Summary, rb.Result, rb.IsError, rb.Status
					tc.DurationMs, tc.DiffPath, tc.DiffOld, tc.DiffNew = rb.DurationMs, rb.DiffPath, rb.DiffOld, rb.DiffNew
					tc.Changes, tc.Details = rb.Changes, rb.Details
					if records[i+1].AnsweredBy != "" {
						tc.AnsweredBy = records[i+1].AnsweredBy
					}
					if rb.DiffPath != "" && (rb.DiffOld != "" || rb.DiffNew != "") {
						tc.DiffAdded, tc.DiffRemoved = chattools.ComputeDiffCounts(rb.DiffOld, rb.DiffNew)
					}
				}
				sessionops.RecordTouchedFile(view, a.SessionCWD(sessionID), tc.Name, tc.Input, tc.DiffPath)
			}
			i++
		}
		view.Messages = append(view.Messages, m)
	}
	view.Queue = mergeLoadedQueue(queue, view.Queue)
	if view.LastStop == nil && len(view.Messages) > 0 {
		last := view.Messages[len(view.Messages)-1]
		if !last.Mine && !last.Stopped && last.Failed == "" {
			for _, tc := range last.ToolCalls {
				if tc.Summary == "" && tc.Result == "" && !tc.IsError && tc.Status == "" {
					view.LastStop = &session.TurnStop{Reason: session.StopReasonInterrupted}
					break
				}
			}
		}
	}
	if len(a.Panels.SessionWindows) > 0 {
		deskwin.NotifyPopoutWindows(a)
	}
	if s.OnSessionLoaded != nil {
		s.OnSessionLoaded(sessionID)
	}
}

// mergeLoadedQueue 合并磁盘队列快照与加载期间主线程新追加的队列项（按 ID 去重保序），避免旧快照擦掉或重复并发入队项。
func mergeLoadedQueue(diskQueue, liveQueue []session.QueueItem) []session.QueueItem {
	if len(liveQueue) == 0 {
		return diskQueue
	}
	seen := make(map[string]bool, len(diskQueue)+len(liveQueue))
	merged := make([]session.QueueItem, 0, len(diskQueue)+len(liveQueue))
	for _, it := range diskQueue {
		if it.ID != "" {
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
		}
		merged = append(merged, it)
	}
	for _, it := range liveQueue {
		if it.ID != "" && seen[it.ID] {
			continue
		}
		if it.ID != "" {
			seen[it.ID] = true
		}
		merged = append(merged, it)
	}
	return merged
}
