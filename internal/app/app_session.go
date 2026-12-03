// app_session.go 负责当前会话状态查询、标题栏控制、草稿存取、历史导航与会话加载。
package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

func (a *app) currentView() *sessionView {
	if a.currentID == "" {
		return a.draft
	}
	return a.views[a.currentID]
}

func (a *app) currentTitle(m locales.Messages) string {
	for _, summary := range a.sessions {
		if summary.ID == a.currentID && summary.Title != "" {
			return summary.Title
		}
	}
	return m.TrayNewSessionFallback()
}

// buildChatTitleControl 画顶行对话标题（对齐旧 Plume Chat.tsx SessionTitle）：
// 左侧 15×15 文件夹图标 + 常规字重纯文本标题（不响应点击、保留顶行拖窗与长标题截断让位）+ 右侧 28×28 的「⋯」会话操作按钮。
func (a *app) buildChatTitleControl(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	title := a.currentTitle(m)
	ui.Icon(c, iconFolder).Size(15, 15).TextColor(p.inkFaint).Shrink(0)
	ui.Text(c, title).FontSize(a.prefs.fontSizeValue()).FontWeight(400).TextColor(p.ink).SingleLine().Shrink(1).MinWidth(0)
	if a.currentID == "" {
		return
	}
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == a.currentID && a.sessionList.menu.belowAnchor
	sessionID := a.currentID
	iconButton(c, p, iconButtonSpec{
		key:         "chat-title-menu",
		icon:        iconMoreHorizontal,
		label:       m.SidebarSessionActions(),
		tooltip:     m.SidebarSessionActions(),
		noTooltip:   menuOpen,
		size:        28,
		iconSize:    15,
		radius:      p.rBtn,
		active:      menuOpen,
		expanded:    menuOpen,
		hasExpanded: true,
		handle:      &a.chatTitleMenuHandle,
		onClick: func() {
			if a.sessionList.menu != nil && a.sessionList.menu.sessionID == sessionID && a.sessionList.menu.belowAnchor {
				a.closeSessionMenu()
				return
			}
			a.openSessionMenuBelowAnchor(sessionID)
		},
	})
}

// hasActiveChatTitle 说明顶行是否应显示对话标题：欢迎页无标题（对齐旧 Plume TitleBar）。
func (a *app) hasActiveChatTitle() bool {
	if a.currentID != "" {
		return true
	}
	return a.draft != nil && len(a.draft.messages) > 0
}

func (a *app) isRunning(sessionID string) bool {
	view := a.views[sessionID]
	return view != nil && view.cancel != nil
}

func (a *app) saveCurrentDraft() {
	if a.drafts == nil {
		a.drafts = map[string]sessionDraft{}
	}
	if a.input == "" && len(a.attachments) == 0 && len(a.quotes) == 0 {
		delete(a.drafts, a.currentID)
		if entry := a.sessionUIStore[a.currentID]; entry != nil {
			entry.draft = sessionDraft{}
		}
		return
	}
	atts := make([]pendingAttachment, len(a.attachments))
	copy(atts, a.attachments)
	qs := make([]draftQuote, len(a.quotes))
	copy(qs, a.quotes)
	draft := sessionDraft{
		text:        a.input,
		attachments: atts,
		quotes:      qs,
	}
	a.drafts[a.currentID] = draft
	a.sessionUIEntryFor(a.currentID).draft = draft
}

func (a *app) restoreDraft(sessionID string) {
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	a.quotePreviewID = ""
	d, ok := a.drafts[sessionID]
	if !ok && a.sessionUIStore != nil {
		if entry := a.sessionUIStore[sessionID]; entry != nil &&
			(entry.draft.text != "" || len(entry.draft.attachments) > 0 || len(entry.draft.quotes) > 0) {
			d = entry.draft
			ok = true
		}
	}
	if ok {
		a.input = d.text
		a.attachments = make([]pendingAttachment, len(d.attachments))
		copy(a.attachments, d.attachments)
		a.quotes = make([]draftQuote, len(d.quotes))
		copy(a.quotes, d.quotes)
		return
	}
	a.input = ""
	a.attachments = nil
	a.quotes = nil
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进、各会话草稿与面板状态跟着走。
func (a *app) openSession(sessionID string) {
	a.closeTransientPopovers()
	// 切会话时关闭绑定原会话的撤回确认弹窗，避免确认后将旧会话草稿覆写到新会话。
	if a.revertConfirm != nil && a.revertConfirm.sessionID != sessionID {
		a.revertConfirm = nil
	}
	if sessionID != "" {
		a.expandParentForSession(sessionID)
		a.markSessionViewed(sessionID)
	}
	if a.currentID == sessionID {
		if sessionID == "" {
			a.pendingFocus = true
		}
		return
	}
	keepFocus := sessionID == "" || a.composerFocusedLast
	a.saveCurrentDraft()
	a.saveCurrentSessionPanelState()
	a.currentID = sessionID
	a.restoreDraft(sessionID)
	a.restoreSessionPanelState(sessionID)
	if keepFocus {
		a.pendingFocus = true
	}
	if a.historyIdx < len(a.history)-1 {
		a.history = a.history[:a.historyIdx+1]
	}
	a.history = append(a.history, sessionID)
	a.historyIdx = len(a.history) - 1
	a.showSession(sessionID)
	a.syncSessionModelAndEffortOnSwitch()
	a.onWorkspaceChanged()
}

func (a *app) stepHistory(delta int) {
	next, ok := a.historyStepTarget(delta)
	if !ok {
		return
	}
	keepFocus := a.history[next] == "" || a.composerFocusedLast
	a.closeTransientPopovers()
	if a.revertConfirm != nil && a.revertConfirm.sessionID != a.history[next] {
		a.revertConfirm = nil
	}
	a.saveCurrentDraft()
	a.saveCurrentSessionPanelState()
	a.historyIdx = next
	a.currentID = a.history[next]
	a.restoreDraft(a.currentID)
	a.restoreSessionPanelState(a.currentID)
	if keepFocus {
		a.pendingFocus = true
	}
	if a.currentID != "" {
		a.expandParentForSession(a.currentID)
		a.markSessionViewed(a.currentID)
	}
	a.showSession(a.currentID)
	a.syncSessionModelAndEffortOnSwitch()
	a.onWorkspaceChanged()
}

// showSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读记录与排队消息。
func (a *app) showSession(sessionID string) {
	if sessionID == "" {
		a.welcomeShown++
		a.welcomeScroll = ui.ScrollState{}
		a.pendingFocus = true
		return
	}
	if a.views[sessionID] != nil || a.store == nil {
		return
	}
	view := &sessionView{
		id:            sessionID,
		loading:       true,
		groupExpanded: map[string]bool{},
		qnavHovered:   -1,
	}
	a.views[sessionID] = view
	store, update := a.store, a.update
	go func() {
		records, err := store.Records(context.Background(), sessionID)
		var queue []session.QueueItem
		if err == nil {
			queue, _ = store.ListQueue(context.Background(), sessionID)
		}
		update(func() {
			view.loading = false
			if err != nil {
				// 下次点开时再读一次。
				delete(a.views, sessionID)
				a.errorText = err.Error()
				return
			}
			for i := 0; i < len(records); i++ {
				rec := records[i]
				// 纯 tool_result 的用户记录已经配对到前一条助手消息的 toolCalls 中，不在对话流里画成用户气泡。
				if rec.Message.IsToolResultOnly() {
					if n := len(view.messages); n > 0 {
						for _, rb := range rec.Message.ToolResults() {
							if len(rb.Images) > 0 {
								view.messages[n-1].toolImages = append(view.messages[n-1].toolImages, rb.Images...)
							}
						}
					}
					continue
				}
				m := a.storedMessage(rec)
				if len(m.toolCalls) > 0 && i+1 < len(records) && records[i+1].Message.IsToolResultOnly() {
					resByID := map[string]llm.Content{}
					for _, rb := range records[i+1].Message.ToolResults() {
						resByID[rb.ToolUseID] = rb
						if len(rb.Images) > 0 {
							m.toolImages = append(m.toolImages, rb.Images...)
						}
					}
					for _, tc := range m.toolCalls {
						if rb, ok := resByID[tc.id]; ok {
							tc.summary = rb.Summary
							tc.result = rb.Result
							tc.isError = rb.IsError
							tc.status = rb.Status
							tc.durationMs = rb.DurationMs
							tc.diffPath = rb.DiffPath
							tc.diffOld = rb.DiffOld
							tc.diffNew = rb.DiffNew
							if rb.DiffPath != "" && (rb.DiffOld != "" || rb.DiffNew != "") {
								tc.diffAdded, tc.diffRemoved = computeDiffCounts(rb.DiffOld, rb.DiffNew)
							}
						}
						a.recordTouchedFile(view, a.sessionCWD(sessionID), tc.name, tc.input, tc.diffPath)
					}
					i++
				}
				view.messages = append(view.messages, m)
			}
			view.queue = queue
			if len(a.sessionWindows) > 0 {
				a.notifyPopoutWindows()
			}
		})
	}()
}

func (v *sessionView) isGroupOpen(key string) bool {
	if v == nil || v.groupExpanded == nil {
		return false
	}
	return v.groupExpanded[key]
}

func (v *sessionView) setGroupOpen(key string, open bool) {
	if v == nil {
		return
	}
	if v.groupExpanded == nil {
		v.groupExpanded = map[string]bool{}
	}
	v.groupExpanded[key] = open
}

func (v *sessionView) recordUnreadIfAway() {
	if v == nil {
		return
	}
	if !v.listState.AtEnd() && v.scrollState.MaxY-v.scrollState.Y > 8 {
		v.unreadWhileAway++
	}
}

func (a *app) newMessage(mine bool, text string, at time.Time) *chatMessage {
	a.nextMsgID++
	return &chatMessage{id: a.nextMsgID, seq: -1, mine: mine, text: text, createdAt: at, thinkingPinned: true}
}

func (a *app) storedMessage(rec session.Record) *chatMessage {
	msg := rec.Message
	var createdAt time.Time
	if msg.Timestamp > 0 {
		createdAt = time.UnixMilli(msg.Timestamp)
	}
	m := a.newMessage(msg.Role == llm.RoleUser, msg.Text(), createdAt)
	m.seq = rec.Seq
	m.thinking = msg.ThinkingText()
	m.images = msg.Images()
	if len(msg.Attachments) > 0 {
		m.fileRefs = append([]llm.FileAttachment(nil), msg.Attachments...)
	}
	for _, tu := range msg.ToolUses() {
		m.toolCalls = append(m.toolCalls, &toolCallEntry{
			id:    tu.ID,
			name:  tu.Name,
			input: tu.Input,
			done:  true,
		})
	}
	m.done = true
	m.stopped = msg.StopReason == llm.StopAborted
	m.failed = msg.ErrorMessage
	if m.failed != "" {
		m.failedHint = classifyFailureHint(m.failed)
	}
	if msg.StartedAt > 0 {
		m.startedAt = time.UnixMilli(msg.StartedAt)
	}
	if msg.FirstWordAt > 0 {
		m.firstWordAt = time.UnixMilli(msg.FirstWordAt)
	}
	if msg.FinishedAt > 0 {
		m.finishedAt = time.UnixMilli(msg.FinishedAt)
	}
	if msg.Usage != nil {
		u := *msg.Usage
		m.usage = &u
		m.outputTokens = msg.Usage.Output
	}
	return m
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		list, err := store.List(context.Background())
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				return
			}
			a.sessions = list
			if a.refreshTray != nil {
				a.refreshTray()
			}
			a.notifyPopoutWindows()
		})
	}()
}
