// app_actions.go 负责续跑、重试、行内编辑、撤回确认、会话分叉、消息引用与灯箱控制。
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

// continueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (a *app) continueCurrent() {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || view.loading || view.truncating {
		return
	}
	a.startTurn(view, "", nil, true, model)
}

// retryLastTurn 从最近一条用户消息重新发出。
func (a *app) retryLastTurn() {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || view.loading || view.truncating {
		return
	}
	var lastUser *chatMessage
	for i := len(view.messages) - 1; i >= 0; i-- {
		if view.messages[i].mine && view.messages[i].seq >= 0 {
			lastUser = view.messages[i]
			break
		}
	}
	if lastUser == nil {
		return
	}
	a.truncateAndRunTurn(view, lastUser.seq, lastUser.text, lastUser.images, model, lastUser.fileRefs...)
}

// beginInlineEdit 让最后一条用户消息在气泡原地切换成内嵌编辑框（对齐旧 Plume UserBubble + MessageEditor）。
func (a *app) beginInlineEdit(c *ui.Context, msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.cancel != nil || view.truncating || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	for _, m := range view.messages {
		m.inlineEditing = false
	}
	msg.inlineEditing = true
	msg.inlineEditDraft = msg.text
	msg.inlineEditFocus = true
	if c != nil {
		msg.inlineEditHandle.Focus(c)
	}
}

func (a *app) cancelInlineEdit(msg *chatMessage) {
	if msg == nil {
		return
	}
	msg.inlineEditing = false
	msg.inlineEditDraft = ""
}

func (a *app) submitInlineEdit(msg *chatMessage) {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || view.truncating || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	edited := strings.TrimSpace(msg.inlineEditDraft)
	msg.inlineEditing = false
	msg.inlineEditDraft = ""
	if edited == "" && len(msg.images) == 0 {
		return
	}
	a.truncateAndRunTurn(view, msg.seq, edited, msg.images, model, msg.fileRefs...)
}

// requestRevertMessage 撤回指定用户消息：最后一条直接撤回并放回输入框，更早的弹确认框（对齐旧 Plume RevertAction）。
func (a *app) requestRevertMessage(c *ui.Context, msg *chatMessage, isLastUser bool) {
	view := a.currentView()
	if view == nil || view.id == "" || view.cancel != nil || view.truncating || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	if isLastUser {
		a.revertConfirm = &revertConfirmState{
			sessionID: view.id,
			seq:       msg.seq,
			restore:   msg.text,
		}
		a.confirmRevertMessage(c)
		return
	}
	a.openRevertConfirm(msg)
}

func (a *app) openRevertConfirm(msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.id == "" || view.cancel != nil || view.truncating || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	preview := strings.TrimSpace(msg.text)
	if r := []rune(preview); len(r) > 60 {
		preview = string(r[:60]) + "…"
	}
	a.revertConfirm = &revertConfirmState{
		sessionID: view.id,
		seq:       msg.seq,
		preview:   preview,
		restore:   msg.text,
	}
}

func (a *app) confirmRevertMessage(c *ui.Context) {
	st := a.revertConfirm
	if st == nil {
		return
	}
	a.revertConfirm = nil
	view := a.views[st.sessionID]
	if view == nil || view.disposed || view.cancel != nil || view.truncating || a.store == nil {
		return
	}
	view.truncating = true
	prevMessages := append([]*chatMessage(nil), view.messages...)
	prevInput := a.input
	prevAtts := append([]pendingAttachment(nil), a.attachments...)
	kept := make([]*chatMessage, 0, len(view.messages))
	var restoredImgs []llm.Content
	for _, m := range view.messages {
		if m.seq == st.seq {
			restoredImgs = m.images
		}
		if m.seq >= 0 && m.seq < st.seq {
			kept = append(kept, m)
		}
	}
	view.messages = kept
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	a.pendingDraft = st.restore
	a.pendingDraftSet = true
	a.pendingFocusEnd = true
	a.attachments = nil
	for _, img := range restoredImgs {
		a.nextAttachmentID++
		a.attachments = append(a.attachments, pendingAttachment{
			id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
			name:      img.Name,
			isImage:   true,
			mediaType: img.MediaType,
			mediaPath: img.Path,
		})
	}
	if c != nil {
		a.inputHandle.Focus(c)
	}

	store, update, sid, seq, restoredText := a.store, a.update, st.sessionID, st.seq, st.restore
	go func() {
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		update(func() {
			view.truncating = false
			if view.disposed || a.views[sid] != view {
				return
			}
			if err != nil {
				view.messages = prevMessages
				unchanged := (a.pendingDraftSet && a.pendingDraft == restoredText) || (!a.pendingDraftSet && a.input == restoredText)
				if a.currentID == sid && unchanged {
					a.input = prevInput
					a.pendingDraft = prevInput
					a.pendingDraftSet = true
					a.pendingDraftFromPopout = false
					a.attachments = prevAtts
					a.pushDraftToSessionWindow(sid, prevInput)
				}
				a.notifyPopoutWindows()
				a.pushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
				return
			}
			a.replaceSessionSummary(updated)
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) truncateAndRunTurn(view *sessionView, fromSeq int, text string, images []llm.Content, model composerModel, fileRefs ...llm.FileAttachment) {
	if a.store == nil || view == nil || view.disposed || view.truncating || view.cancel != nil {
		return
	}
	view.truncating = true
	// 保存旧消息快照并用新切片截断，写库失败时完整回滚避免内存与落盘分裂。
	prevMessages := append([]*chatMessage(nil), view.messages...)
	kept := make([]*chatMessage, 0, len(view.messages))
	for _, m := range view.messages {
		if m.seq >= 0 && m.seq < fromSeq {
			kept = append(kept, m)
		}
	}
	view.messages = kept
	store, update, sid := a.store, a.update, view.id
	go func() {
		updated, err := store.TruncateFrom(context.Background(), sid, fromSeq)
		update(func() {
			view.truncating = false
			if view.disposed || a.views[sid] != view {
				return
			}
			if err != nil {
				view.messages = prevMessages
				a.notifyPopoutWindows()
				a.pushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			a.replaceSessionSummary(updated)
			if view.cancel != nil {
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
func (a *app) forkAtMessage(msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.id == "" || msg == nil || msg.seq < 0 || a.store == nil || a.forkingSession {
		return
	}
	a.forkingSession = true
	throughSeq := msg.seq
	var restoreText string
	var restoreImages []llm.Content
	if msg.mine {
		throughSeq = msg.seq - 1
		restoreText = msg.text
		restoreImages = append([]llm.Content(nil), msg.images...)
	}
	store, update, sid := a.store, a.update, view.id
	go func() {
		forked, err := store.Fork(context.Background(), sid, throughSeq)
		update(func() {
			a.forkingSession = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppForkFailedToast(err.Error()), Type: "error"})
				return
			}
			a.sessions = append([]session.Summary{forked}, a.sessions...)
			a.openSession(forked.ID)
			if restoreText != "" || len(restoreImages) > 0 {
				a.pendingDraft = restoreText
				a.pendingDraftSet = true
				a.pendingFocusEnd = true
				a.pendingFocus = true
				a.attachments = nil
				for _, img := range restoreImages {
					a.nextAttachmentID++
					a.attachments = append(a.attachments, pendingAttachment{
						id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
						name:      img.Name,
						isImage:   true,
						mediaType: img.MediaType,
						mediaPath: img.Path,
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
	a.nextQuoteID++
	a.quotes = append(a.quotes, draftQuote{
		id:   fmt.Sprintf("q-%d", a.nextQuoteID),
		text: text,
		from: from,
	})
	if c != nil {
		a.inputHandle.Focus(c)
	}
}

func (a *app) removeQuote(id string) {
	if a.quotePreviewID == id {
		a.quotePreviewID = ""
	}
	next := a.quotes[:0]
	for _, q := range a.quotes {
		if q.id != id {
			next = append(next, q)
		}
	}
	a.quotes = next
}

// quoteMessage 把一条消息摘要引用到输入框上方。
func (a *app) quoteMessage(c *ui.Context, msg *chatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.mine {
		from = "user"
	}
	a.addQuote(c, msg.text, from)
}

func (a *app) openImageLightbox(images []lightboxImage, index int) {
	if len(images) == 0 {
		return
	}
	if index < 0 || index >= len(images) {
		index = 0
	}
	a.closeTransientPopovers()
	cp := make([]lightboxImage, len(images))
	copy(cp, images)
	a.lightbox = &imageLightboxState{images: cp, index: index, scale: 1}
}

func (a *app) closeImageLightbox() {
	a.lightbox = nil
}
