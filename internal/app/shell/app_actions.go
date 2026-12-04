// app_actions.go 负责续跑、重试、行内编辑、撤回确认、会话分叉、消息引用与灯箱控制。
package shell

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
)

// continueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (a *app) continueCurrent() {
	a.continueSession(a.CurrentID)
}

// continueSession 接着指定会话中断或失败的回复继续生成（供主窗与独立会话窗复用）。
func (a *app) continueSession(sessionID string) {
	view := a.CurrentView()
	model, ok := a.ActiveModel()
	if sessionID != "" && sessionID != a.CurrentID {
		view = a.Views[sessionID]
		model, ok = chatmodelmenu.ModelForSession(&a.App, sessionID)
	}
	if !ok || a.Agent == nil || view == nil || view.Id == "" || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting {
		return
	}
	a.startTurn(view, "", nil, true, model)
}

// retryLastTurn 从最近一条用户消息重新发出。
func (a *app) retryLastTurn() {
	view := a.CurrentView()
	model, ok := a.ActiveModel()
	if !ok || a.Agent == nil || view == nil || view.Id == "" || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting {
		return
	}
	var lastUser *state.ChatMessage
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if view.Messages[i].Mine && view.Messages[i].Seq >= 0 {
			lastUser = view.Messages[i]
			break
		}
	}
	if lastUser == nil {
		return
	}
	a.truncateAndRunTurn(view, lastUser.Seq, lastUser.Text, lastUser.Images, model, lastUser.FileRefs...)
}

// beginInlineEdit 让最后一条用户消息在气泡原地切换成内嵌编辑框（对齐旧 Plume UserBubble + MessageEditor）。
func (a *app) beginInlineEdit(c *ui.Context, msg *state.ChatMessage) {
	view := a.CurrentView()
	if view == nil || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	for _, m := range view.Messages {
		m.InlineEditing = false
	}
	msg.InlineEditing = true
	msg.InlineEditDraft = msg.Text
	msg.InlineEditFocus = true
	if c != nil {
		msg.InlineEditHandle.Focus(c)
	}
}

func (a *app) cancelInlineEdit(msg *state.ChatMessage) {
	if msg == nil {
		return
	}
	msg.InlineEditing = false
	msg.InlineEditDraft = ""
}

func (a *app) submitInlineEdit(msg *state.ChatMessage) {
	view := a.CurrentView()
	model, ok := a.ActiveModel()
	if !ok || a.Agent == nil || view == nil || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	edited := strings.TrimSpace(msg.InlineEditDraft)
	msg.InlineEditing = false
	msg.InlineEditDraft = ""
	if edited == "" && len(msg.Images) == 0 {
		return
	}
	a.truncateAndRunTurn(view, msg.Seq, edited, msg.Images, model, msg.FileRefs...)
}

// requestRevertMessage 撤回指定用户消息：最后一条直接撤回并放回输入框，更早的弹确认框（对齐旧 Plume RevertAction）。
func (a *app) requestRevertMessage(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
	view := a.CurrentView()
	if view == nil || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	if isLastUser {
		a.RevertConfirm = &state.RevertConfirmState{
			SessionID: view.Id,
			Seq:       msg.Seq,
			Restore:   msg.Text,
		}
		a.confirmRevertMessage(c)
		return
	}
	a.openRevertConfirm(msg)
}

func (a *app) openRevertConfirm(msg *state.ChatMessage) {
	view := a.CurrentView()
	if view == nil || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	preview := strings.TrimSpace(msg.Text)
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

func (a *app) confirmRevertMessage(c *ui.Context) {
	st := a.RevertConfirm
	if st == nil {
		return
	}
	a.RevertConfirm = nil
	view := a.Views[st.SessionID]
	if view == nil || view.Disposed || view.Cancel != nil || view.Truncating || view.Compacting || a.Store == nil {
		return
	}
	view.Truncating = true
	prevMessages := append([]*state.ChatMessage(nil), view.Messages...)
	prevInput := a.Input
	prevAtts := append([]state.PendingAttachment(nil), a.Attachments...)
	kept := make([]*state.ChatMessage, 0, len(view.Messages))
	var restoredImgs []llm.Content
	for _, m := range view.Messages {
		if m.Seq == st.Seq {
			restoredImgs = m.Images
		}
		if m.Seq >= 0 && m.Seq < st.Seq {
			kept = append(kept, m)
		}
	}
	view.Messages = kept
	a.InputHistoryCursor = -1
	a.InputHistoryBackup = ""
	a.PendingDraft = st.Restore
	a.PendingDraftSet = true
	a.PendingFocusEnd = true
	a.Attachments = nil
	for _, img := range restoredImgs {
		a.NextAttachmentID++
		a.Attachments = append(a.Attachments, state.PendingAttachment{
			Id:        fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:      img.Name,
			IsImage:   true,
			MediaType: img.MediaType,
			MediaPath: img.Path,
		})
	}
	if c != nil {
		a.InputHandle.Focus(c)
	}

	if a.Agent != nil && st.SessionID != "" {
		// 撤回前立刻抢占取消在途后台空闲压缩，防止过期压缩结果脏写覆盖。
		a.Agent.DeliveryBus().CancelIdle(st.SessionID)
	}
	store, update, sid, seq, restoredText := a.Store, a.Update, st.SessionID, st.Seq, st.Restore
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
			ctxRec, _ = store.Context(context.Background(), sid) // 读失败时按空上下文同步清理内存残留。
			if updated.MessageCount == 0 && presets != nil {
				presets.Forget(sid)
			}
		}
		update(func() {
			view.Truncating = false
			if view.Disposed || a.Views[sid] != view {
				return
			}
			if err != nil {
				view.Messages = prevMessages
				unchanged := (a.PendingDraftSet && a.PendingDraft == restoredText) || (!a.PendingDraftSet && a.Input == restoredText)
				if a.CurrentID == sid && unchanged {
					a.Input = prevInput
					a.PendingDraft = prevInput
					a.PendingDraftSet = true
					a.PendingDraftFromPopout = false
					a.Attachments = prevAtts
					deskwin.PushDraftToSessionWindow(&a.App, sid, prevInput)
				}
				deskwin.NotifyPopoutWindows(&a.App)
				a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(&a.App, updated)
			deskwin.NotifyPopoutWindows(&a.App)
		})
	}()
}

func (a *app) truncateAndRunTurn(view *state.SessionView, fromSeq int, text string, images []llm.Content, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	if a.Store == nil || view == nil || view.Disposed || view.Truncating || view.Compacting || view.Cancel != nil {
		return
	}
	view.Truncating = true
	// 保存旧消息快照并用新切片截断，写库失败时完整回滚避免内存与落盘分裂。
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
			ctxRec, _ = store.Context(context.Background(), sid) // 读失败时按空上下文同步清理内存残留。
			if updated.MessageCount == 0 && presets != nil {
				presets.Forget(sid)
			}
		}
		update(func() {
			view.Truncating = false
			if view.Disposed || a.Views[sid] != view {
				return
			}
			if err != nil {
				view.Messages = prevMessages
				deskwin.NotifyPopoutWindows(&a.App)
				a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			view.CompactionRuns = ctxRec.Runs
			view.ContextEstimate = ctxRec.Estimate
			view.LastStop = updated.Stop
			sidebarsess.ReplaceSessionSummary(&a.App, updated)
			if view.Cancel != nil {
				return
			}
			a.startTurn(view, text, images, false, model, fileRefs...)
		})
	}()
}

// forkAtMessage 从指定消息分叉出一个新会话并切换过去（对齐旧 Plume ForkAction）：
// - 在助手回复上分叉：新会话保留到该回复，输入框空；
// - 在用户问题上分叉：新会话停在它之前，把该问题文字和图片放回新会话输入框；
// 原会话不动，运行中也照样可用。
func (a *app) forkAtMessage(msg *state.ChatMessage) {
	view := a.CurrentView()
	if view == nil || view.Id == "" || msg == nil || msg.Seq < 0 || a.Store == nil || a.ForkingSession {
		return
	}
	a.ForkingSession = true
	throughSeq := msg.Seq
	var restoreText string
	var restoreImages []llm.Content
	if msg.Mine {
		throughSeq = msg.Seq - 1
		restoreText = msg.Text
		restoreImages = append([]llm.Content(nil), msg.Images...)
	}
	store, update, sid := a.Store, a.Update, view.Id
	presets, lifeCtx := a.AgentRuntime.PromptPresets, a.LifeCtx
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		forked, err := store.Fork(context.Background(), sid, throughSeq)
		if err == nil && presets != nil {
			// 分叉成功即刻锁定父会话身份副本，防止原会话随后被删除导致继承丢失。
			presets.ForRequest(forked.ID, sid, true)
		}
		update(func() {
			a.ForkingSession = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppForkFailedToast(err.Error()), Type: "error"})
				return
			}
			a.Sessions = append([]session.Summary{forked}, a.Sessions...)
			a.openSession(forked.ID)
			if restoreText != "" || len(restoreImages) > 0 {
				a.PendingDraft = restoreText
				a.PendingDraftSet = true
				a.PendingFocusEnd = true
				a.PendingFocus = true
				a.Attachments = nil
				for _, img := range restoreImages {
					a.NextAttachmentID++
					a.Attachments = append(a.Attachments, state.PendingAttachment{
						Id:        fmt.Sprintf("att-%d", a.NextAttachmentID),
						Name:      img.Name,
						IsImage:   true,
						MediaType: img.MediaType,
						MediaPath: img.Path,
					})
				}
			}
		})
	}()
}

// addQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (a *app) addQuote(c *ui.Context, rawText, from string) {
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
	a.NextQuoteID++
	a.Quotes = append(a.Quotes, state.DraftQuote{
		Id:   fmt.Sprintf("q-%d", a.NextQuoteID),
		Text: text,
		From: from,
	})
	if c != nil {
		a.InputHandle.Focus(c)
	}
}

func (a *app) removeQuote(id string) {
	if a.QuotePreviewID == id {
		a.QuotePreviewID = ""
	}
	next := a.Quotes[:0]
	for _, q := range a.Quotes {
		if q.Id != id {
			next = append(next, q)
		}
	}
	a.Quotes = next
}

// quoteMessage 把一条消息摘要引用到输入框上方。
func (a *app) quoteMessage(c *ui.Context, msg *state.ChatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.Mine {
		from = "user"
	}
	a.addQuote(c, msg.Text, from)
}
