// session_revert.go 承接按目标会话作用域化的快捷撤回、撤回确认、写库失败草稿回滚与截断重发编排。
package sessionops

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// RequestRevertMessageSimpleFor 处理无文件变更的快捷撤回：最后一条立即确认，更早消息打开确认框。
func RequestRevertMessageSimpleFor(
	a *state.App,
	sessionID string,
	msg *state.ChatMessage,
	isLastUser bool,
	confirmFn func(),
) {
	view := ResolveViewForMessage(a, sessionID, msg)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	if isLastUser {
		a.Overlays.RevertConfirm = &state.RevertConfirmState{
			SessionID: view.Id,
			Seq:       msg.Seq,
			Restore:   msg.Text,
		}
		if confirmFn != nil {
			confirmFn()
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
	a.Overlays.RevertConfirm = &state.RevertConfirmState{
		SessionID: view.Id,
		Seq:       msg.Seq,
		Preview:   preview,
		Restore:   msg.Text,
	}
	a.Signals.Notify(kit.DomainOverlays)
}

// ConfirmRevertMessage 执行撤回确认：仅向目标会话恢复草稿，截断写库失败时按会话精确回滚内存与草稿。
func ConfirmRevertMessage(a *state.App) {
	if a == nil || a.Overlays.RevertConfirm == nil {
		return
	}
	st := a.Overlays.RevertConfirm
	a.Overlays.RevertConfirm = nil
	a.Signals.Notify(kit.DomainOverlays)
	view := a.Views[st.SessionID]
	if view == nil || view.Disposed || view.Cancel != nil || view.Truncating || view.Compacting || a.RT.Store == nil {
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
	RestoreSessionDraft(a, st.SessionID, restoredDraft, restoredAtts, true)
	a.Signals.Notify(kit.DomainChat)
	restoredSnap := state.SessionDraft{
		Text:        restoredDraft,
		Attachments: append([]state.PendingAttachment(nil), restoredAtts...),
		Quotes:      append([]state.DraftQuote(nil), prevDraft.Quotes...),
	}

	if a.RT.Agent != nil && st.SessionID != "" {
		// 撤回前立刻抢占取消在途后台空闲压缩，防止过期压缩结果脏写覆盖。
		a.RT.Agent.DeliveryBus().CancelIdle(st.SessionID)
	}
	rt, store, sid, seq := a.RT, a.RT.Store, st.SessionID, st.Seq
	presets, lifeCtx, onTruncated := rt.PromptPresets, rt.LifeCtx, rt.OnSessionTruncated
	run := func(async bool) {
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		var ctxRec session.ContextRecord
		if err == nil {
			if onTruncated != nil && sid != "" {
				onTruncated(sid)
			}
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
				rollbackRevertedDraft(a, sid, restoredSnap, prevDraft)
				a.Signals.Notify(kit.DomainChat, kit.DomainComposer)
				deskwin.NotifyPopoutWindows(a)
				a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(a, updated)
			a.Signals.Notify(kit.DomainChat)
			deskwin.NotifyPopoutWindows(a)
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func rollbackRevertedDraft(a *state.App, sid string, restored, prev state.SessionDraft) {
	if a.CurrentID == sid {
		textUnchanged := (a.Composer.PendingDraftSet && a.Composer.PendingDraft == restored.Text) || (!a.Composer.PendingDraftSet && a.Composer.Input == restored.Text)
		if textUnchanged && slices.Equal(a.Composer.Attachments, restored.Attachments) && draftQuotesEqual(a.Composer.Quotes, restored.Quotes) {
			saveSessionDraftStore(a, sid, prev)
			a.Composer.Input = prev.Text
			a.Composer.PendingDraft = prev.Text
			a.Composer.PendingDraftSet = true
			a.Composer.PendingDraftFromPopout = false
			a.Composer.AttachmentChips.Reset()
			a.Composer.QuoteChips.Reset()
			a.Composer.Attachments = append([]state.PendingAttachment(nil), prev.Attachments...)
			a.Composer.Quotes = append([]state.DraftQuote(nil), prev.Quotes...)
			deskwin.PushDraftToSessionWindow(a, sid, prev.Text)
		}
		return
	}
	cur := SnapshotSessionDraft(a, sid)
	if cur.Text == restored.Text && slices.Equal(cur.Attachments, restored.Attachments) && draftQuotesEqual(cur.Quotes, restored.Quotes) {
		saveSessionDraftStore(a, sid, prev)
		deskwin.PushDraftToSessionWindow(a, sid, prev.Text)
	}
}

func draftQuotesEqual(a, b []state.DraftQuote) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Id != b[i].Id || a[i].Text != b[i].Text || a[i].From != b[i].From {
			return false
		}
	}
	return true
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
	TruncateAndRunTurnWithHook(a, view, fromSeq, text, images, model, startTurn, nil, fileRefs...)
}

// TruncateAndRunTurnWithHook 原子截断目标会话记录并启动新回合；写库成功后回调 onTruncated 通知外部状态清理，写库失败时完整回滚内存消息。
func TruncateAndRunTurnWithHook(
	a *state.App,
	view *state.SessionView,
	fromSeq int,
	text string,
	images []llm.Content,
	model state.ComposerModel,
	startTurn StartTurnFn,
	onTruncated func(sessionID string),
	fileRefs ...llm.FileAttachment,
) {
	if a == nil || a.RT.Store == nil || view == nil || view.Disposed || view.Truncating || view.Compacting || view.Cancel != nil {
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
	a.Signals.Notify(kit.DomainChat)
	if a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	rt, store, sid := a.RT, a.RT.Store, view.Id
	presets, lifeCtx := rt.PromptPresets, rt.LifeCtx
	if onTruncated == nil {
		onTruncated = rt.OnSessionTruncated
	}
	run := func(async bool) {
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, fromSeq)
		var ctxRec session.ContextRecord
		if err == nil {
			if onTruncated != nil && sid != "" {
				onTruncated(sid)
			}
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
				a.Signals.Notify(kit.DomainChat)
				deskwin.NotifyPopoutWindows(a)
				a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(a, updated)
			a.Signals.Notify(kit.DomainChat)
			if view.Cancel != nil || startTurn == nil {
				return
			}
			startTurn(view, text, images, false, model, fileRefs...)
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}
