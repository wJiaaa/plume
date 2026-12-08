// session_draft.go 负责输入草稿按会话/项目隔离存取、会话视图废弃清理与对话引用管理。
package sessionctl

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

// ActiveDraftStorage 返回当前激活主舞台窗格的输入草稿与历史游标指针。
func (s *Controller) ActiveDraftStorage() (*pane.ComposerDraftState, *int) {
	a := s.App
	if a.Composer.Panes.IsSplit() {
		if ap := a.Composer.Panes.Active(); ap != nil {
			return &ap.Composer.ComposerDraftState, &ap.Composer.InputHistoryCursor
		}
	}
	return &a.Composer.ComposerDraftState, &a.Composer.InputHistoryCursor
}

// ActiveAc 返回当前激活主舞台窗格的自动补全状态（单屏用 a.Ac，分屏用激活窗格 Composer.Ac）。
func (s *Controller) ActiveAc() *state.ComposerAutocompleteState {
	a := s.App
	if a.Composer.Panes.IsSplit() {
		if ap := a.Composer.Panes.Active(); ap != nil {
			return &ap.Composer.Ac
		}
	}
	return &a.Composer.Ac
}

// DraftStorageKey 返回草稿存储键：有会话 ID 用 sessionID，空白页按当前选中项目隔离。
func (s *Controller) DraftStorageKey(sessionID string) string {
	if sessionID != "" {
		return sessionID
	}
	return "blank:" + s.App.Prefs.SelectedProjectID
}

// SaveCurrentDraft 保存当前输入框文本、附件与引用到当前会话或项目草稿槽。
func (s *Controller) SaveCurrentDraft() {
	a := s.App
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	key := s.DraftStorageKey(a.CurrentID)
	src, _ := s.ActiveDraftStorage()
	if src.Input == "" && len(src.Attachments) == 0 && len(src.Quotes) == 0 {
		delete(a.Drafts, key)
		if entry := a.Composer.SessionUIStore[key]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		a.Signals.Notify(kit.DomainSidebar)
		return
	}
	draft := state.SessionDraft{
		Text:        src.Input,
		Attachments: append([]state.PendingAttachment(nil), src.Attachments...),
		Quotes:      append([]state.DraftQuote(nil), src.Quotes...),
	}
	a.Drafts[key] = draft
	a.SessionUIEntryFor(key).Draft = draft
	a.Signals.Notify(kit.DomainSidebar)
}

// RestoreDraft 恢复目标会话或项目空白页之前保存的输入草稿。
func (s *Controller) RestoreDraft(sessionID string) {
	a := s.App
	dst, histCursor := s.ActiveDraftStorage()
	*histCursor = -1
	dst.InputHistoryBackup = ""
	dst.QuotePreviewID = ""
	dst.AttachmentChips.Reset()
	dst.QuoteChips.Reset()
	key := s.DraftStorageKey(sessionID)
	d, ok := a.Drafts[key]
	if !ok && a.Composer.SessionUIStore != nil {
		if entry := a.Composer.SessionUIStore[key]; entry != nil &&
			(entry.Draft.Text != "" || len(entry.Draft.Attachments) > 0 || len(entry.Draft.Quotes) > 0) {
			d = entry.Draft
			ok = true
		}
	}
	if ok {
		dst.Input = d.Text
		dst.Attachments = append([]state.PendingAttachment(nil), d.Attachments...)
		dst.Quotes = append([]state.DraftQuote(nil), d.Quotes...)
		a.Signals.Notify(kit.DomainComposer)
		return
	}
	dst.Input, dst.Attachments, dst.Quotes = "", nil, nil
	a.Signals.Notify(kit.DomainComposer)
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
	if a.RT != nil && a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().ForgetSession(view.Id)
	}
	a.DismissApprovalsForSession(view.Id)
	a.AgentRuntime.Workflow.CleanupSession(view.Id, view.UiKey())
	sessionops.ClearSessionPermissionOverride(a, view.Id)
	if view.Cancel != nil {
		view.Cancel()
		view.Cancel = nil
	}
	if view.TitleCancel != nil {
		view.TitleCancel()
		view.TitleCancel = nil
	}
	if !wasDisposed && view.Id != "" {
		shellbuiltin.PublishSessionClosed(a, view.Id)
	}
	a.Signals.Notify(kit.DomainChat, kit.DomainComposer, kit.DomainOverlays)
}

// ClearSessionConfirmModals 清理不属于目标会话的撤回/退回确认弹窗。
func (s *Controller) ClearSessionConfirmModals(targetID string) {
	a := s.App
	if a.Overlays.RevertConfirm != nil && a.Overlays.RevertConfirm.SessionID != targetID {
		a.Overlays.RevertConfirm = nil
	}
	if rm := a.AgentRuntime.Workflow.RevertModal; rm != nil && rm.SessionID != targetID {
		a.AgentRuntime.Workflow.RevertModal = nil
	}
	if uc := a.AgentRuntime.Workflow.UndoConfirm; uc != nil && uc.SessionID != targetID {
		a.AgentRuntime.Workflow.UndoConfirm = nil
	}
}

// NotifySessionSwitched 向内置插件发布会话切换事件。
func (s *Controller) NotifySessionSwitched(prevID, nextID string) {
	shellbuiltin.PublishSessionSwitch(s.App, prevID, nextID)
}

// AddQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (s *Controller) AddQuote(rawText, from string) {
	a := s.App
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > 600 {
		text = string(r[:600]) + "…"
	}
	if from != "user" {
		from = "assistant"
	}
	a.Composer.NextQuoteID++
	a.Composer.Quotes = append(a.Composer.Quotes, state.DraftQuote{
		Id:            fmt.Sprintf("q-%d", a.Composer.NextQuoteID),
		Text:          text,
		From:          from,
		PendingInsert: true,
	})
	a.Signals.Notify(kit.DomainComposer)
	if a.Composer.InputHandle != (ui.Element{}) {
		a.Composer.InputHandle.Focus()
	}
}

// RemoveQuote 按 ID 移除待发引用签。
func (s *Controller) RemoveQuote(id string) {
	a := s.App
	if a.Composer.QuotePreviewID == id {
		a.Composer.QuotePreviewID = ""
		a.Composer.QuoteChips.AnchorRect = ui.Rect{}
	}
	next := a.Composer.Quotes[:0]
	for _, q := range a.Composer.Quotes {
		if q.Id != id {
			next = append(next, q)
		}
	}
	a.Composer.Quotes = next
	a.Composer.QuoteChips.Version++
	a.Signals.Notify(kit.DomainComposer)
}

// QuoteMessage 把一条消息摘要引用到输入框上方。
func (s *Controller) QuoteMessage(msg *state.ChatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.Mine {
		from = "user"
	}
	s.AddQuote(msg.SpokenText(), from)
}
