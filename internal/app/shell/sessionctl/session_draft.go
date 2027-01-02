// session_draft.go 负责输入草稿按会话/项目隔离存取、会话视图废弃清理与对话引用管理。
package sessionctl

import (
	"strings"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

// SaveCurrentDraft 保存当前窗格的草稿并刷新侧栏标记。
func (s *Controller) SaveCurrentDraft() {
	s.App.SavePaneDraft(s.App.ActivePane())
	s.App.SidebarSignals().BumpSessions()
}

// RestoreDraft 将已保存草稿恢复到刚切换的窗格。
func (s *Controller) RestoreDraft() {
	active := s.App.ActivePane()
	s.App.RestorePaneDraft(active)
	comp := active.EnsureComposer()
	compSig := comp.ComposerSignals()
	compSig.PushDraftSync(comp.Input, false, false, false)
	compSig.BumpDraft()
	compSig.BumpAutocomplete()
	if ps := s.App.PaneScopeFor(active); ps != nil {
		ps.SyncTransientComposerPopovers()
	}
}

func mergeComposerDraftText(existing, incoming string, appendMode bool) string {
	if incoming == "" {
		return existing
	}
	if !appendMode || strings.TrimSpace(existing) == "" {
		return incoming
	}
	if strings.HasSuffix(existing, "\n") || strings.HasPrefix(incoming, "\n") {
		return existing + incoming
	}
	return existing + "\n" + incoming
}

// ApplyComposerDraft 定向更新输入内容，空 ID 在调用时解析为活跃会话，不改变焦点。
func (s *Controller) ApplyComposerDraft(sessionID, text string, appendMode bool, attachPaths []string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = s.App.ActiveSessionID()
	}
	s.ApplyDraftToTarget(s.App.DraftTarget(sessionID), text, appendMode, attachPaths)
}

// ApplyDraftToTarget 在主线程写入发起时定位的草稿，跨项目切换后仍使用原空白页。
func (s *Controller) ApplyDraftToTarget(target state.DraftTarget, text string, appendMode bool, attachPaths []string) {
	app := s.App
	if editor := app.DraftPane(target); editor != nil {
		composer := editor.EnsureComposer()
		merged := mergeComposerDraftText(composer.Input, text, appendMode)
		if len(attachPaths) > 0 {
			s.attachFilePaths(editor, attachPaths, false)
		}
		if text == "" && (appendMode || len(attachPaths) > 0) {
			app.SavePaneDraft(editor)
			app.SidebarSignals().BumpSessions()
			return
		}
		app.UpdateSessionDraft(target.SessionID, state.SessionDraft{Text: merged, Attachments: composer.Attachments, Quotes: composer.Quotes})
		if mainPane := app.MainDraftPane(target.SessionID); mainPane != nil {
			mc := mainPane.EnsureComposer()
			ms := mc.ComposerSignals()
			ms.PushDraftSync(mc.PendingDraft, false, false, mc.PendingFocusEnd)
			ms.BumpDraft()
			ms.BumpAutocomplete()
			if ps := app.PaneScopeFor(mainPane); ps != nil {
				ps.SyncTransientComposerPopovers()
			}
		}
		return
	}
	draft := app.SavedDraft(target)
	draft.Text = mergeComposerDraftText(draft.Text, text, appendMode)
	for _, path := range s.limitAttachmentBatch(attachPaths) {
		attachment, err := deskmedia.LoadFileAttachment(app, path)
		if err != nil {
			app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		draft.Attachments = append(draft.Attachments, attachment)
	}
	app.SaveDraft(target, draft)
	app.SidebarSignals().BumpSessions()
}

// ApplyStreamingDraftToTarget 在主线程对目标会话输入框执行浅灰流式草稿预览、定稿或取消。
// 当目标会话挂载在可见窗格时，直接原地更新富文本预览跨度并保持单步撤销，不派发会洗掉浅灰标签的全量 DraftSync。
func (s *Controller) ApplyStreamingDraftToTarget(target state.DraftTarget, mode, text string) bool {
	if s == nil || s.App == nil {
		return false
	}
	app := s.App
	if editor := app.DraftPane(target); editor != nil {
		composer := editor.EnsureComposer()
		compSig := composer.ComposerSignals()
		switch mode {
		case "preview_begin":
			composer.ComposerField.BeginStreamingPreview(&composer.Input)
			if text != "" {
				composer.ComposerField.UpdateStreamingPreview(text, &composer.Input)
			}
			if composer.InputHandle.Valid() {
				composer.InputHandle.Focus()
			}
		case "preview_update":
			composer.ComposerField.UpdateStreamingPreview(text, &composer.Input)
		case "preview_commit":
			composer.ComposerField.CommitStreamingPreview(text, &composer.Input)
		case "preview_cancel":
			composer.ComposerField.CancelStreamingPreview(&composer.Input)
		default:
			return false
		}
		app.SavePaneDraft(editor)
		compSig.BumpDraft()
		if mode == "preview_commit" || mode == "preview_cancel" {
			app.SidebarSignals().BumpSessions()
		}
		return true
	}
	if mode == "preview_commit" && text != "" {
		draft := app.SavedDraft(target)
		draft.Text = mergeComposerDraftText(draft.Text, text, true)
		app.SaveDraft(target, draft)
		app.SidebarSignals().BumpSessions()
		return true
	}
	return mode == "preview_cancel" || mode == "preview_begin" || mode == "preview_update"
}

// AppendComposerPrompt 将面板操作产生的提示词追加到当前窗格并聚焦输入框。
func (s *Controller) AppendComposerPrompt(prompt string) {
	target := s.App.ActivePane()
	composer := target.EnsureComposer()
	if current := strings.TrimSpace(composer.Input); current != "" {
		prompt = current + "\n\n" + prompt
	}
	composer.PendingFocus = true
	s.ApplyComposerDraft(target.SessionID, prompt, false, nil)
}

// DiscardDraft 摘除未转正的草稿视图、清空草稿权限投影并释放其在途任务，返回是否有草稿被丢弃。
func (s *Controller) DiscardDraft() bool {
	if s.App != nil {
		s.App.AgentRuntime.Workflow.DiscardDraftPerm()
	}
	discarded := s.App.DiscardDraftView(s.DisposeSessionView)
	if discarded && s.App != nil {
		s.App.SyncStageNav()
	}
	return discarded
}

// DisposeSessionView 标记会话视图已废弃，清空待续发/排队队列并取消在途请求与自动标题，防止回调在孤儿视图上重启新轮。
func (s *Controller) DisposeSessionView(view *state.SessionView) {
	a := s.App
	if view == nil {
		return
	}
	wasDisposed := view.Disposed
	view.Disposed = true
	view.PendingSendNow = nil
	view.PendingResend = nil
	view.Queue = nil
	view.QueueOpGen++
	view.NativeUI = state.SessionNativeUIStates{}
	if a.RT != nil && a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().ForgetSession(view.Id)
	}
	a.DismissApprovalsForSession(view.Id)
	a.AgentRuntime.Workflow.CleanupSession(view.Id, view.UiKey())
	if view.Cancel != nil {
		view.Cancel()
		view.Cancel = nil
	}
	if view.TitleCancel != nil {
		view.TitleCancel()
		view.TitleCancel = nil
	}
	if !wasDisposed && view.Id != "" {
		s.publishSessionMetaEvent("session.closed", view.Id, "")
	}
	a.SidebarSignals().BumpSessions()
	a.ViewSignal(view.Id, view).BumpLifecycle()
	a.SyncAnyRunning()
	for _, p := range a.DraftPanes() {
		if p != nil && p.SessionID == view.Id {
			p.EnsureComposer().ComposerSignals().BumpDraft()
		}
	}
}

const maxFileQuoteRunes = 4000

// AddFileQuote 追加一条来自右侧文件预览的划词引用到目标主会话输入框（支持双分屏与弹出预览窗自动路由）。
func (s *Controller) AddFileQuote(q pane.DraftQuote, sessionID string, fromPopout bool) {
	a := s.App
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > maxFileQuoteRunes {
		text = string(r[:maxFileQuoteRunes]) + "…"
	}
	target, inPopoutSession := s.resolveFileQuoteTargetPane(strings.TrimSpace(sessionID), fromPopout)
	if target == nil {
		return
	}
	comp := target.EnsureComposer()
	prefix := "q"
	if !target.IsPrimary() && target.ID != "" {
		prefix = target.ID + "-q"
	}
	q.Id = comp.NextUniqueQuoteID(prefix)
	q.Text = text
	q.From = "file"
	q.Handle = ui.Element{}
	q.PendingInsert = true
	comp.Quotes = append(comp.Quotes, q)
	comp.PendingFocus = true
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	if fromPopout && !inPopoutSession && a.Host.FocusMainWindow != nil {
		a.Host.FocusMainWindow()
	}
	comp.ComposerSignals().BumpDraft()
	if inPopoutSession {
		deskwin.NotifyPopoutWindows(a)
	}
}

func (s *Controller) resolveFileQuoteTargetPane(sessionID string, fromPopout bool) (target *pane.ChatPane, inPopoutSession bool) {
	a := s.App
	writable := func(cp *pane.ChatPane) bool {
		return cp != nil && !cp.Child.ReadOnly && !cp.Child.ComposerDisabled
	}
	if fromPopout && sessionID != "" {
		if mainPane := a.MainDraftPane(sessionID); writable(mainPane) {
			return mainPane, false
		}
		if sw := a.SessionWindows[sessionID]; sw != nil && !sw.Closing {
			if p := sw.EnsurePane(); writable(p) {
				return p, true
			}
		}
	}
	if active := a.ActivePane(); writable(active) {
		return active, false
	}
	return nil, false
}

// AddQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (s *Controller) AddQuote(rawText, from string) {
	a := s.App
	if _, ok := a.Composer.AddQuote(rawText, from, "q"); !ok {
		return
	}
	a.Composer.ComposerSignals().BumpDraft()
	if a.Composer.InputHandle != (ui.Element{}) {
		a.Composer.InputHandle.Focus()
	}
}

// RemoveQuote 按 ID 移除待发引用签。
func (s *Controller) RemoveQuote(id string) {
	a := s.App
	removed, closedPreview := a.Composer.RemoveQuoteByID(id)
	if !removed && a.Composer.QuotePreviewID == id {
		a.Composer.QuotePreviewID = ""
		a.Composer.QuoteChips.AnchorRect = ui.Rect{}
		closedPreview = true
	}
	if !removed {
		a.Composer.QuoteChips.Version++
	}
	a.Composer.ComposerSignals().BumpDraft()
	if closedPreview {
		if ps := a.PaneScopeFor(a.PrimaryPane()); ps != nil {
			ps.SyncTransientComposerPopovers()
		}
	}
}
