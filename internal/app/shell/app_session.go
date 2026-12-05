// app_session.go 负责当前会话标题栏、草稿存取、双分屏焦点对调与收起、历史导航与会话加载。
package shell

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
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

func (a *app) sessionTitleOrFallback(sessionID string, m locales.Messages) string {
	if t := a.sessionTitleByID(sessionID); t != "" {
		return t
	}
	return m.TrayNewSessionFallback()
}

func (a *app) currentTitle(m locales.Messages) string {
	return a.sessionTitleOrFallback(a.CurrentID, m)
}

// buildChatTitleControl 画顶行对话标题（对齐旧 Plume Chat.tsx SessionTitle）。
func (a *app) buildChatTitleControl(c *ui.Context, p theme.Palette) {
	a.buildChatTitleControlFor(c, p, a.CurrentID, "", &a.ChatTitleMenuHandle)
}

// buildChatTitleControlFor 为指定会话与窗格句柄画顶行标题与「更多」会话菜单（单屏与双分屏共用）。
func (a *app) buildChatTitleControlFor(c *ui.Context, p theme.Palette, sessionID, keySuffix string, handle *ui.Handle) {
	m := locales.In(c.Locale())
	if sessionID != "" {
		ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
	}
	ui.Text(c, a.sessionTitleOrFallback(sessionID, m)).FontSize(a.Prefs.FontSizeValue()).FontWeight(400).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
	if sessionID == "" {
		return
	}
	menuOpen := a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID && a.SessionList.Menu.BelowAnchor
	btnKey := "chat-title-menu"
	if keySuffix != "" {
		btnKey = "chat-title-menu-" + keySuffix
	}
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key: btnKey, Icon: icons.MoreHorizontal,
		Label: m.SidebarSessionActions(), Tooltip: m.SidebarSessionActions(), NoTooltip: menuOpen,
		Size: 28, IconSize: 15, Radius: p.RBtn,
		Active: menuOpen, Expanded: menuOpen, HasExpanded: true, Handle: handle,
		OnClick: func() {
			if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID && a.SessionList.Menu.BelowAnchor {
				a.CloseSessionMenu()
				return
			}
			sidebarsess.OpenSessionMenuBelowAnchor(&a.App, sessionID)
		},
	})
}

// hasActiveChatTitle 说明顶行是否应显示对话标题：欢迎页无标题（对齐旧 Plume TitleBar）。
func (a *app) hasActiveChatTitle() bool {
	return a.CurrentID != "" || (a.Draft != nil && len(a.Draft.Messages) > 0)
}

func (a *app) activeDraftStorage() (*pane.ComposerDraftState, *int) {
	if a.Panes.IsSplit() {
		if ap := a.Panes.Active(); ap != nil {
			return &ap.Composer.ComposerDraftState, &ap.Composer.InputHistoryCursor
		}
	}
	return &a.ComposerDraftState, &a.InputHistoryCursor
}

func (a *app) saveCurrentDraft() {
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	src, _ := a.activeDraftStorage()
	if src.Input == "" && len(src.Attachments) == 0 && len(src.Quotes) == 0 {
		delete(a.Drafts, a.CurrentID)
		if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		return
	}
	draft := state.SessionDraft{
		Text:        src.Input,
		Attachments: append([]state.PendingAttachment(nil), src.Attachments...),
		Quotes:      append([]state.DraftQuote(nil), src.Quotes...),
	}
	a.Drafts[a.CurrentID] = draft
	a.SessionUIEntryFor(a.CurrentID).Draft = draft
}

func (a *app) restoreDraft(sessionID string) {
	dst, histCursor := a.activeDraftStorage()
	*histCursor = -1
	dst.InputHistoryBackup = ""
	dst.QuotePreviewID = ""
	dst.AttachmentChips.Reset()
	d, ok := a.Drafts[sessionID]
	if !ok && a.SessionUIStore != nil {
		if entry := a.SessionUIStore[sessionID]; entry != nil &&
			(entry.Draft.Text != "" || len(entry.Draft.Attachments) > 0 || len(entry.Draft.Quotes) > 0) {
			d = entry.Draft
			ok = true
		}
	}
	if ok {
		dst.Input = d.Text
		dst.Attachments = append([]state.PendingAttachment(nil), d.Attachments...)
		dst.Quotes = append([]state.DraftQuote(nil), d.Quotes...)
		return
	}
	dst.Input, dst.Attachments, dst.Quotes = "", nil, nil
}

func (a *app) prepareSessionSwitch(sessionID string) {
	a.AgentRuntime.LeaveExtensions()
	a.LeavePluginRailPage()
	a.CloseTransientPopovers()
	// 切会话时关闭绑定原会话的撤回确认弹窗，避免确认后将旧会话草稿覆写到新会话。
	if a.RevertConfirm != nil && a.RevertConfirm.SessionID != sessionID {
		a.RevertConfirm = nil
	}
	if rm := a.AgentRuntime.Workflow.RevertModal; rm != nil && rm.SessionID != sessionID {
		a.AgentRuntime.Workflow.RevertModal = nil
	}
	if uc := a.AgentRuntime.Workflow.UndoConfirm; uc != nil && uc.SessionID != sessionID {
		a.AgentRuntime.Workflow.UndoConfirm = nil
	}
}

func (a *app) publishSessionMetaEvent(kind stateplugins.SessionEventKind, sessionID, paneID string) {
	if a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	ev := stateplugins.SessionEvent{
		Kind:      kind,
		SessionID: sessionID,
		PaneID:    paneID,
		CWD:       a.SessionCWD(sessionID),
	}
	if s, ok := a.FindSession(sessionID); ok {
		ev.ParentID = s.ParentID()
		ev.ProjectID = s.ProjectID
	}
	a.AgentRuntime.Plugins.PublishEvent(ev)
}

func (a *app) otherSplitPaneFor(sessionID string) *pane.ChatPane {
	if !a.Panes.IsSplit() || sessionID == "" {
		return nil
	}
	other := a.Panes.PaneForSession(sessionID)
	active := a.Panes.Active()
	if other == nil || (active != nil && other.ID == active.ID) {
		return nil
	}
	return other
}

// focusOtherSplitPane 在双分屏下将焦点原地切到已打开目标会话的另一窗格，同步面板状态并发布 pane.focus_changed 事件。
func (a *app) focusOtherSplitPane(target *pane.ChatPane, sessionID string) {
	keepFocus := a.ComposerFocusedLast
	a.saveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(&a.App)
	a.Panes.SetActive(target.ID)
	a.CurrentID = sessionID
	deskwin.RestoreSessionPanelState(&a.App, sessionID)
	panelframe.SyncOpenPanelsWorkspace(&a.App, false)
	if keepFocus {
		target.Composer.PendingFocus = true
	}
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
	sidebarproj.OnWorkspaceChanged(&a.App)
	a.publishSessionMetaEvent(stateplugins.EventPaneFocusChanged, sessionID, target.ID)
}

func (a *app) commitSessionSwitch(prevID, sessionID string, keepFocus bool) {
	a.saveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(&a.App)
	a.CurrentID = sessionID
	if a.Panes.IsSplit() {
		if ap := a.Panes.Active(); ap != nil {
			ap.SessionID = sessionID
		}
	}
	a.restoreDraft(sessionID)
	deskwin.RestoreSessionPanelState(&a.App, sessionID)
	if keepFocus {
		dst, _ := a.activeDraftStorage()
		dst.PendingFocus = true
	}
	a.showSession(sessionID)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
	sidebarproj.OnWorkspaceChanged(&a.App)
	if prevID != sessionID {
		a.publishSessionMetaEvent(stateplugins.EventSessionClosed, prevID, "")
		a.publishSessionMetaEvent(stateplugins.EventSessionOpened, sessionID, "")
	}
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进、各会话草稿、双分屏焦点与面板状态跟着走。
func (a *app) openSession(sessionID string) {
	a.prepareSessionSwitch(sessionID)
	if sessionID != "" {
		sidebarsess.ExpandParentForSession(&a.App, sessionID)
		sidebarsess.MarkSessionViewed(&a.App, sessionID)
	}
	if a.CurrentID == sessionID {
		if sessionID == "" {
			dst, _ := a.activeDraftStorage()
			dst.PendingFocus = true
		}
		return
	}
	if other := a.otherSplitPaneFor(sessionID); other != nil {
		a.focusOtherSplitPane(other, sessionID)
		return
	}
	// 当前激活分屏为空白页且切往两屏之外的会话时，先保存当前空白草稿再自动收起分屏回到单屏打开。
	if a.Panes.IsSplit() && a.CurrentID == "" {
		a.saveCurrentDraft()
		a.Panes.ClosePane(a.Panes.OtherPaneID(a.Panes.ActiveID))
	}
	prevID := a.CurrentID
	keepFocus := sessionID == "" || a.ComposerFocusedLast
	if a.HistoryIdx < len(a.History)-1 {
		a.History = a.History[:a.HistoryIdx+1]
	}
	a.History = append(a.History, sessionID)
	a.HistoryIdx = len(a.History) - 1
	a.commitSessionSwitch(prevID, sessionID, keepFocus)
}

func (a *app) stepHistory(delta int) {
	next, ok := sidebarsess.HistoryStepTarget(&a.App, delta)
	if !ok {
		return
	}
	targetID := a.History[next]
	a.prepareSessionSwitch(targetID)
	a.HistoryIdx = next
	if targetID != "" {
		sidebarsess.ExpandParentForSession(&a.App, targetID)
		sidebarsess.MarkSessionViewed(&a.App, targetID)
	}
	if other := a.otherSplitPaneFor(targetID); other != nil {
		a.focusOtherSplitPane(other, targetID)
		return
	}
	a.commitSessionSwitch(a.CurrentID, targetID, targetID == "" || a.ComposerFocusedLast)
}

// showSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读记录与排队消息。
func (a *app) showSession(sessionID string) {
	if sessionID == "" {
		a.WelcomeShown++
		a.WelcomeScroll = ui.ScrollState{}
		a.PendingFocus = true
		return
	}
	if a.Views[sessionID] != nil || a.Store == nil {
		return
	}
	view := &state.SessionView{
		Id:            sessionID,
		Loading:       true,
		GroupExpanded: map[string]bool{},
		QnavHovered:   -1,
	}
	a.Views[sessionID] = view
	store, update := a.Store, a.Update
	go func() {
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
		update(func() {
			view.Loading = false
			if err != nil {
				delete(a.Views, sessionID)
				a.ErrorText = err.Error()
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			a.AgentRuntime.Workflow.EnsureInit()
			a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = ctxRec.PlanMode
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
				if rec.Message.Synthetic {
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
				m := a.storedMessage(rec)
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
						a.recordTouchedFile(view, a.SessionCWD(sessionID), tc.Name, tc.Input, tc.DiffPath)
					}
					i++
				}
				view.Messages = append(view.Messages, m)
			}
			view.Queue = queue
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
			if len(a.SessionWindows) > 0 {
				deskwin.NotifyPopoutWindows(&a.App)
			}
		})
	}()
}

func (a *app) newMessage(mine bool, text string, at time.Time) *state.ChatMessage {
	a.NextMsgID++
	return &state.ChatMessage{Id: a.NextMsgID, Seq: -1, Mine: mine, Text: text, CreatedAt: at, ThinkingPinned: true}
}

func (a *app) storedMessage(rec session.Record) *state.ChatMessage {
	return sessionops.StoredMessage(&a.App, rec)
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	sessionops.ReloadSessions(&a.App)
}
