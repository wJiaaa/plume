// session_revert.go 承接按目标会话作用域化的快捷撤回、撤回确认、写库失败草稿回滚与截断重发编排。
package sessionops

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// RequestRevertMessageSimpleFor 处理无文件变更的快捷撤回：最后一条立即确认，更早消息打开确认框。
func RequestRevertMessageSimpleFor(
	a *state.App,
	c *ui.Context,
	sessionID string,
	msg *state.ChatMessage,
	isLastUser bool,
	confirmFn func(*ui.Context),
) {
	view := ResolveViewForMessage(a, sessionID, msg)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	if isLastUser {
		a.RevertConfirm = &state.RevertConfirmState{
			SessionID: view.Id,
			Seq:       msg.Seq,
			Restore:   msg.Text,
		}
		if confirmFn != nil {
			confirmFn(c)
		}
		return
	}
	OpenRevertConfirmFor(a, view.Id, msg)
}

// OpenRevertConfirmFor 打开绑定至目标会话的撤回二次确认弹窗。
func OpenRevertConfirmFor(a *state.App, sessionID string, msg *state.ChatMessage) {
	view := ResolveViewForMessage(a, sessionID, msg)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	preview := strings.TrimSpace(msg.SpokenText())
	if r := []rune(preview); len(r) > 60 {
		preview = string(r[:60]) + "…"
	}
	a.RevertConfirm = &state.RevertConfirmState{
		SessionID: view.Id,
		Seq:       msg.Seq,
		Preview:   preview,
		Restore:   msg.Text,
	}
}

// ConfirmRevertMessage 执行撤回确认：仅向目标会话恢复草稿，截断写库失败时按会话精确回滚内存与草稿。
func ConfirmRevertMessage(a *state.App, c *ui.Context) {
	if a == nil || a.RevertConfirm == nil {
		return
	}
	st := a.RevertConfirm
	a.RevertConfirm = nil
	view := a.Views[st.SessionID]
	if view == nil || view.Disposed || view.Cancel != nil || view.Truncating || view.Compacting || a.Store == nil {
		return
	}
	view.Truncating = true
	prevMessages := append([]*state.ChatMessage(nil), view.Messages...)
	prevDraft := SnapshotSessionDraft(a, st.SessionID)
	kept := make([]*state.ChatMessage, 0, len(view.Messages))
	var targetMsg *state.ChatMessage
	for _, m := range view.Messages {
		if m.Seq == st.Seq {
			targetMsg = m
		}
		if m.Seq >= 0 && m.Seq < st.Seq {
			kept = append(kept, m)
		}
	}
	view.Messages = kept
	restoredDraft, restoredAtts := deskmedia.RestoreAttachmentsFromMessage(a, targetMsg)
	if targetMsg == nil {
		restoredDraft = st.Restore
	}
	RestoreSessionDraft(a, c, st.SessionID, restoredDraft, restoredAtts, true)

	if a.Agent != nil && st.SessionID != "" {
		// 撤回前立刻抢占取消在途后台空闲压缩，防止过期压缩结果脏写覆盖。
		a.Agent.DeliveryBus().CancelIdle(st.SessionID)
	}
	store, update, sid, seq, restoredText := a.Store, a.Update, st.SessionID, st.Seq, restoredDraft
	presets, lifeCtx := a.AgentRuntime.PromptPresets, a.LifeCtx
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		var ctxRec session.ContextRecord
		if err == nil {
			ctxRec, _ = store.Context(context.Background(), sid)
			if updated.MessageCount == 0 && presets != nil {
				presets.Forget(sid)
			}
		}
		apply := func() {
			view.Truncating = false
			if view.Disposed || a.Views[sid] != view {
				return
			}
			if err != nil {
				view.Messages = prevMessages
				rollbackRevertedDraft(a, sid, restoredText, prevDraft)
				deskwin.NotifyPopoutWindows(a)
				a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(a, updated)
			deskwin.NotifyPopoutWindows(a)
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

func rollbackRevertedDraft(a *state.App, sid, restoredText string, prev state.SessionDraft) {
	if a.CurrentID == sid {
		unchanged := (a.PendingDraftSet && a.PendingDraft == restoredText) || (!a.PendingDraftSet && a.Input == restoredText)
		if unchanged {
			saveSessionDraftStore(a, sid, prev)
			a.Input = prev.Text
			a.PendingDraft = prev.Text
			a.PendingDraftSet = true
			a.PendingDraftFromPopout = false
			a.AttachmentChips.Reset()
			a.Attachments = append([]state.PendingAttachment(nil), prev.Attachments...)
			deskwin.PushDraftToSessionWindow(a, sid, prev.Text)
		}
		return
	}
	cur := SnapshotSessionDraft(a, sid)
	if cur.Text == restoredText {
		saveSessionDraftStore(a, sid, prev)
		deskwin.PushDraftToSessionWindow(a, sid, prev.Text)
	}
}

// TruncateAndRunTurn 原子截断目标会话记录并启动新回合；写库失败时完整回滚内存消息。
func TruncateAndRunTurn(
	a *state.App,
	view *state.SessionView,
	fromSeq int,
	text string,
	images []llm.Content,
	model state.ComposerModel,
	startTurn StartTurnFn,
	fileRefs ...llm.FileAttachment,
) {
	if a == nil || a.Store == nil || view == nil || view.Disposed || view.Truncating || view.Compacting || view.Cancel != nil {
		return
	}
	view.Truncating = true
	prevMessages := append([]*state.ChatMessage(nil), view.Messages...)
	kept := make([]*state.ChatMessage, 0, len(view.Messages))
	for _, m := range view.Messages {
		if m.Seq >= 0 && m.Seq < fromSeq {
			kept = append(kept, m)
		}
	}
	view.Messages = kept
	if a.Agent != nil && view.Id != "" {
		a.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	store, update, sid := a.Store, a.Update, view.Id
	presets, lifeCtx := a.AgentRuntime.PromptPresets, a.LifeCtx
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, fromSeq)
		var ctxRec session.ContextRecord
		if err == nil {
			ctxRec, _ = store.Context(context.Background(), sid)
			if updated.MessageCount == 0 && presets != nil {
				presets.Forget(sid)
			}
		}
		apply := func() {
			view.Truncating = false
			if view.Disposed || a.Views[sid] != view {
				return
			}
			if err != nil {
				view.Messages = prevMessages
				deskwin.NotifyPopoutWindows(a)
				a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(a, updated)
			if view.Cancel != nil || startTurn == nil {
				return
			}
			startTurn(view, text, images, false, model, fileRefs...)
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}
