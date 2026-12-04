// app_session.go 负责当前会话状态查询、标题栏控制、草稿存取、历史导航与会话加载。
package shell

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskwin "plume/internal/app/desktop/windows"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/state"
)

func (a *app) currentTitle(m locales.Messages) string {
	for _, summary := range a.Sessions {
		if summary.ID == a.CurrentID && summary.Title != "" {
			return summary.Title
		}
	}
	return m.TrayNewSessionFallback()
}

// buildChatTitleControl 画顶行对话标题（对齐旧 Plume Chat.tsx SessionTitle）：
// 左侧 15×15 文件夹图标 + 常规字重纯文本标题（不响应点击、保留顶行拖窗与长标题截断让位）+ 右侧 28×28 的「⋯」会话操作按钮。
func (a *app) buildChatTitleControl(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	title := a.currentTitle(m)
	ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
	ui.Text(c, title).FontSize(a.Prefs.FontSizeValue()).FontWeight(400).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
	if a.CurrentID == "" {
		return
	}
	menuOpen := a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == a.CurrentID && a.SessionList.Menu.BelowAnchor
	sessionID := a.CurrentID
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:         "chat-title-menu",
		Icon:        icons.MoreHorizontal,
		Label:       m.SidebarSessionActions(),
		Tooltip:     m.SidebarSessionActions(),
		NoTooltip:   menuOpen,
		Size:        28,
		IconSize:    15,
		Radius:      p.RBtn,
		Active:      menuOpen,
		Expanded:    menuOpen,
		HasExpanded: true,
		Handle:      &a.ChatTitleMenuHandle,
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
	if a.CurrentID != "" {
		return true
	}
	return a.Draft != nil && len(a.Draft.Messages) > 0
}

func (a *app) saveCurrentDraft() {
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	if a.Input == "" && len(a.Attachments) == 0 && len(a.Quotes) == 0 {
		delete(a.Drafts, a.CurrentID)
		if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		return
	}
	atts := make([]state.PendingAttachment, len(a.Attachments))
	copy(atts, a.Attachments)
	qs := make([]state.DraftQuote, len(a.Quotes))
	copy(qs, a.Quotes)
	draft := state.SessionDraft{
		Text:        a.Input,
		Attachments: atts,
		Quotes:      qs,
	}
	a.Drafts[a.CurrentID] = draft
	a.SessionUIEntryFor(a.CurrentID).Draft = draft
}

func (a *app) restoreDraft(sessionID string) {
	a.InputHistoryCursor = -1
	a.InputHistoryBackup = ""
	a.QuotePreviewID = ""
	a.AttachmentChips.Reset()
	d, ok := a.Drafts[sessionID]
	if !ok && a.SessionUIStore != nil {
		if entry := a.SessionUIStore[sessionID]; entry != nil &&
			(entry.Draft.Text != "" || len(entry.Draft.Attachments) > 0 || len(entry.Draft.Quotes) > 0) {
			d = entry.Draft
			ok = true
		}
	}
	if ok {
		a.Input = d.Text
		a.Attachments = make([]state.PendingAttachment, len(d.Attachments))
		copy(a.Attachments, d.Attachments)
		a.Quotes = make([]state.DraftQuote, len(d.Quotes))
		copy(a.Quotes, d.Quotes)
		return
	}
	a.Input = ""
	a.Attachments = nil
	a.Quotes = nil
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进、各会话草稿与面板状态跟着走。
func (a *app) openSession(sessionID string) {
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
	if sessionID != "" {
		sidebarsess.ExpandParentForSession(&a.App, sessionID)
		sidebarsess.MarkSessionViewed(&a.App, sessionID)
	}
	if a.CurrentID == sessionID {
		if sessionID == "" {
			a.PendingFocus = true
		}
		return
	}
	keepFocus := sessionID == "" || a.ComposerFocusedLast
	a.saveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(&a.App)
	a.CurrentID = sessionID
	a.restoreDraft(sessionID)
	deskwin.RestoreSessionPanelState(&a.App, sessionID)
	if keepFocus {
		a.PendingFocus = true
	}
	if a.HistoryIdx < len(a.History)-1 {
		a.History = a.History[:a.HistoryIdx+1]
	}
	a.History = append(a.History, sessionID)
	a.HistoryIdx = len(a.History) - 1
	a.showSession(sessionID)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
	sidebarproj.OnWorkspaceChanged(&a.App)
}

func (a *app) stepHistory(delta int) {
	next, ok := sidebarsess.HistoryStepTarget(&a.App, delta)
	if !ok {
		return
	}
	keepFocus := a.History[next] == "" || a.ComposerFocusedLast
	a.CloseTransientPopovers()
	if a.RevertConfirm != nil && a.RevertConfirm.SessionID != a.History[next] {
		a.RevertConfirm = nil
	}
	if rm := a.AgentRuntime.Workflow.RevertModal; rm != nil && rm.SessionID != a.History[next] {
		a.AgentRuntime.Workflow.RevertModal = nil
	}
	if uc := a.AgentRuntime.Workflow.UndoConfirm; uc != nil && uc.SessionID != a.History[next] {
		a.AgentRuntime.Workflow.UndoConfirm = nil
	}
	a.saveCurrentDraft()
	deskwin.SaveCurrentSessionPanelState(&a.App)
	a.HistoryIdx = next
	a.CurrentID = a.History[next]
	a.restoreDraft(a.CurrentID)
	deskwin.RestoreSessionPanelState(&a.App, a.CurrentID)
	if keepFocus {
		a.PendingFocus = true
	}
	if a.CurrentID != "" {
		sidebarsess.ExpandParentForSession(&a.App, a.CurrentID)
		sidebarsess.MarkSessionViewed(&a.App, a.CurrentID)
	}
	a.showSession(a.CurrentID)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
	sidebarproj.OnWorkspaceChanged(&a.App)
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
				// 下次点开时再读一次。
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
				// 内部合成指令消息（如续写提示、系统提醒等）仅留给模型，不在聊天界面展示气泡。
				if rec.Message.Synthetic {
					continue
				}
				// 纯 tool_result 的用户记录已经配对到前一条助手消息的 toolCalls 中，不在对话流里画成用户气泡。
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
							tc.Summary = rb.Summary
							tc.Result = rb.Result
							tc.IsError = rb.IsError
							tc.Status = rb.Status
							tc.DurationMs = rb.DurationMs
							tc.DiffPath = rb.DiffPath
							tc.DiffOld = rb.DiffOld
							tc.DiffNew = rb.DiffNew
							tc.Changes = rb.Changes
							tc.Details = rb.Details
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
			// 若崩溃前最后一条助手回复带有未配对的 tool_use 且无显式停机记录，标为中断恢复态。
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
	msg := rec.Message
	var createdAt time.Time
	if msg.Timestamp > 0 {
		createdAt = time.UnixMilli(msg.Timestamp)
	}
	m := a.newMessage(msg.Role == llm.RoleUser, msg.Text(), createdAt)
	m.DisplayText = msg.DisplayText
	m.Seq = rec.Seq
	m.Steered = msg.Steered
	m.ModelID = msg.Model
	m.Thinking = msg.ThinkingText()
	m.Images = msg.Images()
	if len(msg.Attachments) > 0 {
		m.FileRefs = append([]llm.FileAttachment(nil), msg.Attachments...)
	}
	for _, tu := range msg.ToolUses() {
		m.ToolCalls = append(m.ToolCalls, &state.ToolCallEntry{
			Id:    tu.ID,
			Name:  tu.Name,
			Input: tu.Input,
			Done:  true,
		})
	}
	m.Done = true
	m.Stopped = msg.StopReason == llm.StopAborted
	m.Failed = msg.ErrorMessage
	if m.Failed != "" {
		m.FailedHint = classifyFailureHint(m.Failed)
	}
	if msg.StartedAt > 0 {
		m.StartedAt = time.UnixMilli(msg.StartedAt)
	}
	if msg.FirstWordAt > 0 {
		m.FirstWordAt = time.UnixMilli(msg.FirstWordAt)
	}
	if msg.FinishedAt > 0 {
		m.FinishedAt = time.UnixMilli(msg.FinishedAt)
	}
	if msg.Usage != nil {
		u := *msg.Usage
		m.Usage = &u
		m.OutputTokens = msg.Usage.Output
	}
	return m
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	if a.Store == nil {
		return
	}
	store, update := a.Store, a.Update
	go func() {
		list, err := store.List(context.Background())
		update(func() {
			if err != nil {
				a.ErrorText = err.Error()
				return
			}
			a.Sessions = list
			if a.RefreshTray != nil {
				a.RefreshTray()
			}
			deskwin.NotifyPopoutWindows(&a.App)
		})
	}()
}
