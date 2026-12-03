// app_queue.go 负责输入框发送调度、异步扩展触发、待发送消息队列管理与截断重跑。
package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

// send 发一句纯文本，兼容现有测试与快捷调用。
func (a *app) send(text string) {
	a.sendMessage(text, nil, "")
}

// sendFromComposer 提交输入框里的文字、引文与附件；若会话正在跑则排进队列。
func (a *app) sendFromComposer(text string) {
	atts := make([]pendingAttachment, len(a.attachments))
	copy(atts, a.attachments)
	qs := make([]draftQuote, len(a.quotes))
	copy(qs, a.quotes)
	a.input = ""
	a.attachments = nil
	a.quotes = nil
	a.quotePreviewID = ""
	a.ac.open = false
	a.ac.items = nil
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	delete(a.drafts, a.currentID)
	if entry := a.sessionUIStore[a.currentID]; entry != nil {
		entry.draft = sessionDraft{}
	}
	if trimmed := strings.TrimSpace(text); trimmed == "/clear" {
		a.openSession("")
		return
	}
	if text != "" {
		snap, needsIO := a.captureComposerExpandSnapshot(text)
		if needsIO && a.update != nil {
			update := a.update
			rawText := text
			targetID := a.currentID
			targetView := a.currentView()
			go func() {
				expanded, scanned, cmds, skills := expandComposerTextWithSnapshot(rawText, snap)
				update(func() {
					if scanned {
						a.applyScannedLocalExtensions(snap.extKey, cmds, skills)
					}
					if a.currentID == targetID {
						a.sendMessageWithQuotes(expanded, atts, qs)
						return
					}
					// 若发送时还在草稿态但期间刚完成 adoptDraft 拿到正式会话 ID，仍投递给原视图避免被吞进空草稿。
					if targetID == "" && targetView != nil && targetView.id != "" {
						if v := a.views[targetView.id]; v != nil {
							a.sendMessageToView(v, false, expanded, atts, qs)
							return
						}
					}
					// 异步展开期间若用户已切换会话，定向投递到原会话，绝不误发到新切入的会话。
					if targetID != "" {
						if view := a.views[targetID]; view != nil {
							a.sendMessageToView(view, false, expanded, atts, qs)
						}
						return
					}
					// 原先在未保存草稿页且用户已切走：保留展开后内容到新对话草稿。
					if a.drafts == nil {
						a.drafts = map[string]sessionDraft{}
					}
					if _, occupied := a.drafts[""]; !occupied {
						a.drafts[""] = sessionDraft{text: expanded, attachments: atts, quotes: qs}
					}
				})
			}()
			return
		}
		expanded, scanned, cmds, skills := expandComposerTextWithSnapshot(text, snap)
		if scanned {
			a.applyScannedLocalExtensions(snap.extKey, cmds, skills)
		}
		text = expanded
	}
	a.sendMessageWithQuotes(text, atts, qs)
}

func (a *app) sendMessage(rawText string, atts []pendingAttachment, quote string) {
	var qs []draftQuote
	if q := strings.TrimSpace(quote); q != "" {
		qs = []draftQuote{{text: q}}
	}
	a.sendMessageWithQuotes(rawText, atts, qs)
}

func (a *app) sendMessageWithQuotes(rawText string, atts []pendingAttachment, quotes []draftQuote) {
	a.sendMessageToView(a.currentView(), true, rawText, atts, quotes)
}

func (a *app) sendMessageToView(view *sessionView, allowCreateDraft bool, rawText string, atts []pendingAttachment, quotes []draftQuote) {
	outText, images := composeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	targetSessionID := a.currentID
	if view != nil {
		targetSessionID = view.id
	}
	model, ok := a.modelForSession(targetSessionID)
	if !ok || a.agent == nil {
		return
	}
	if view == nil {
		if !allowCreateDraft {
			return
		}
		view = &sessionView{
			groupExpanded: map[string]bool{},
			qnavHovered:   -1,
		}
		a.draft = view
		a.composerArriveAt = time.Now()
	}
	if view.loading || view.truncating {
		return
	}

	// 会话正在跑时：按队列排到本轮之后（有已存会话时持久化到 SQLite）。
	if view.cancel != nil {
		a.enqueueToView(view, outText, images)
		return
	}

	a.startTurn(view, outText, images, false, model)
}

// submitQueueDB 按 FIFO 顺序串行执行队列写库任务，杜绝并发 Enqueue/Remove/Move 乱序导致已发消息复活。
func (a *app) submitQueueDB(fn func()) {
	if fn == nil {
		return
	}
	if a.queueDBCond == nil {
		go fn()
		return
	}
	a.queueDBMu.Lock()
	if a.queueDBClosed {
		a.queueDBMu.Unlock()
		return
	}
	a.queueDBTasks = append(a.queueDBTasks, fn)
	a.queueDBCond.Signal()
	a.queueDBMu.Unlock()
}

func (a *app) runQueueDBLoop() {
	defer close(a.queueDBDone)
	for {
		a.queueDBMu.Lock()
		for len(a.queueDBTasks) == 0 && !a.queueDBClosed {
			a.queueDBCond.Wait()
		}
		if len(a.queueDBTasks) == 0 && a.queueDBClosed {
			a.queueDBMu.Unlock()
			return
		}
		fn := a.queueDBTasks[0]
		a.queueDBTasks[0] = nil
		a.queueDBTasks = a.queueDBTasks[1:]
		a.queueDBMu.Unlock()
		fn()
	}
}

func (a *app) closeQueueDBWriter() {
	if a.queueDBCond == nil {
		return
	}
	a.queueDBMu.Lock()
	if !a.queueDBClosed {
		a.queueDBClosed = true
		a.queueDBCond.Signal()
	}
	a.queueDBMu.Unlock()
	<-a.queueDBDone
}

var nextQueueSeq atomic.Uint64

func (a *app) enqueueToView(view *sessionView, text string, images []llm.Content) {
	seq := nextQueueSeq.Add(1)
	item := session.QueueItem{
		ID:          fmt.Sprintf("q-%d-%d", time.Now().UnixNano(), seq),
		Text:        text,
		Attachments: images,
		CreatedAt:   time.Now().UnixMilli(),
	}
	view.queue = append(view.queue, item)
	if view.id == "" || a.store == nil {
		return
	}
	store, update, sid := a.store, a.update, view.id
	a.submitQueueDB(func() {
		saved, err := store.Enqueue(context.Background(), sid, item)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.queue {
				if view.queue[i].ID == item.ID {
					view.queue[i] = saved
					break
				}
			}
		})
	})
}

func (a *app) removeQueueItem(view *sessionView, itemID string) {
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if view.id != "" && a.store != nil {
		store, update, sid := a.store, a.update, view.id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
}

func (a *app) editQueueItem(c *ui.Context, view *sessionView, itemID string) {
	var picked *session.QueueItem
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			cp := view.queue[i]
			picked = &cp
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.id != "" && a.store != nil {
		store, update, sid := a.store, a.update, view.id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	a.pendingDraft = picked.Text
	a.pendingDraftSet = true
	a.pendingFocusEnd = true
	for _, img := range picked.Attachments {
		if img.Type == "image" {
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
	a.inputHandle.Focus(c)
}

func (a *app) moveQueueItem(view *sessionView, itemID string, delta int) {
	if delta == 0 {
		return
	}
	idx := -1
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	target := min(max(idx+delta, 0), len(view.queue)-1)
	if target == idx {
		return
	}
	// 与拖拽预览及 SQLite 保持一致：移出原位并顺移插入目标位，不做跨多格首尾 swap。
	moved := view.queue[idx]
	rest := make([]session.QueueItem, 0, len(view.queue)-1)
	rest = append(rest, view.queue[:idx]...)
	rest = append(rest, view.queue[idx+1:]...)
	next := make([]session.QueueItem, 0, len(view.queue))
	next = append(next, rest[:target]...)
	next = append(next, moved)
	next = append(next, rest[target:]...)
	view.queue = next
	if view.id != "" && a.store != nil {
		store, update, sid := a.store, a.update, view.id
		a.submitQueueDB(func() {
			if err := store.MoveQueueItem(context.Background(), sid, itemID, delta); err != nil && update != nil {
				update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
}

func (a *app) sendQueueItemNow(view *sessionView, itemID string) {
	if view == nil || view.loading || view.truncating || view.pendingSendNow != nil {
		return
	}
	model, ok := a.modelForSession(view.id)
	if !ok || a.agent == nil {
		return
	}
	var picked *session.QueueItem
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			cp := view.queue[i]
			picked = &cp
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.id != "" && a.store != nil {
		store, update, sid := a.store, a.update, view.id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	if view.cancel != nil {
		view.pendingSendNow = picked
		view.cancel()
		return
	}
	a.startTurn(view, picked.Text, picked.Attachments, false, model)
}

func (a *app) truncateAndRunTurn(view *sessionView, fromSeq int, text string, images []llm.Content, model composerModel) {
	if a.store == nil || view == nil || view.truncating || view.cancel != nil {
		return
	}
	view.truncating = true
	// 立即更新界面显示，后台截断后发新一轮。
	kept := view.messages[:0]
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
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			a.replaceSessionSummary(updated)
			if view.cancel != nil {
				return
			}
			a.startTurn(view, text, images, false, model)
		})
	}()
}
