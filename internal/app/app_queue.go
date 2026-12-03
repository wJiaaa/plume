// app_queue.go 负责输入框发送调度、异步扩展触发、待发送消息队列管理与截断重跑。
package app

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

// send 发一句纯文本，兼容现有测试与快捷调用。
func (a *app) send(text string) {
	a.sendMessage(text, nil, "")
}

// submitComposer 统一处理回车与发送按钮：内置 /clear 与 /commands 免模型校验，普通/自定义消息按当前可用态放行。
func (a *app) submitComposer(raw string, later bool, setText func(string)) {
	trimmed := strings.TrimSpace(raw)
	if isLocalBuiltinSlashCommand(trimmed) {
		a.sendFromComposerCore(raw, later, setText)
		return
	}
	view := a.currentView()
	loading := view != nil && view.loading
	_, hasModel := a.activeModel()
	if loading || !hasModel || a.agent == nil || (trimmed == "" && len(a.attachments) == 0 && len(a.quotes) == 0) {
		return
	}
	a.sendFromComposerCore(raw, later, setText)
}

// sendFromComposer 提交输入框里的文字、引文与附件；若会话正在跑则排进队列。
func (a *app) sendFromComposer(text string) {
	a.sendFromComposerWithMode(text, false)
}

// sendFromComposerWithMode 提交输入框内容；later=true（⌘+Enter）表示忙时强制排队而不插断。
func (a *app) sendFromComposerWithMode(text string, later bool) {
	a.sendFromComposerCore(text, later, nil)
}

func (a *app) sendFromComposerCore(text string, later bool, setText func(string)) {
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(text)); ok && inv.Trigger == '/' {
		switch inv.Name {
		case "clear":
			a.executeBuiltinClear(inv.Rest, setText)
			return
		case "commands":
			a.executeBuiltinManage(inv.Rest, setText)
			return
		}
	}
	if a.ac.expanding {
		return
	}
	atts := make([]pendingAttachment, len(a.attachments))
	copy(atts, a.attachments)
	qs := make([]draftQuote, len(a.quotes))
	copy(qs, a.quotes)

	if text != "" {
		snap, needsIO := a.captureComposerExpandSnapshot(text)
		if needsIO && a.update != nil {
			a.ac.expanding = true
			update := a.update
			targetID := a.currentID
			targetView := a.currentView()
			initialInput := a.input
			savedRaw := text
			go func() {
				res := expandComposerTextWithSnapshot(savedRaw, snap)
				update(func() {
					a.finishAsyncComposerSend(snap.extKey, targetID, targetView, initialInput, atts, qs, later, res)
				})
			}()
			return
		}
		res := expandComposerTextWithSnapshot(text, snap)
		if res.scanned {
			a.applyScannedLocalExtensions(snap.extKey, res.cmds, res.skills)
		}
		if res.errMsg != "" {
			a.pushToast(ui.Toast{Title: res.errMsg, Type: "error"})
			return
		}
		a.clearComposerDraft(setText)
		a.sendMessageToViewWithDelivery(a.currentView(), true, res.text, atts, qs, res.deliver, later)
		return
	}
	a.clearComposerDraft(setText)
	a.sendMessageToViewWithDelivery(a.currentView(), true, "", atts, qs, commands.DeliveryDefault, later)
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
	a.sendMessageToViewWithDelivery(view, allowCreateDraft, rawText, atts, quotes, commands.DeliveryDefault, false)
}

func (a *app) sendMessageToViewWithDelivery(view *sessionView, allowCreateDraft bool, rawText string, atts []pendingAttachment, quotes []draftQuote, deliver commands.Delivery, later bool) {
	outText, images := composeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	fileRefs := extractFileAttachmentRefs(atts)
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

	// 会话正在跑时：声明 deliver: steer 且非 ⌘+Enter 时立即打断当前轮纠偏；
	// 若已有 pendingSendNow 在等旧轮收尾，新 steer 插到队首（所有 followUp 之前）。
	if view.cancel != nil {
		if deliver == commands.DeliverySteer && !later {
			item := newQueueItem(outText, images, fileRefs...)
			if view.pendingSendNow == nil {
				view.pendingSendNow = &item
				view.cancel()
				return
			}
			a.prependToQueue(view, item)
			return
		}
		a.enqueueToView(view, outText, images, fileRefs...)
		return
	}

	// 停机状态且队列非空时：非 steer（或 ⌘+Enter）必须先排到队尾并弹出队首启动，绝不越队抢发。
	if len(view.queue) > 0 && (deliver != commands.DeliverySteer || later) {
		a.enqueueToView(view, outText, images, fileRefs...)
		next := view.queue[0]
		view.queue = view.queue[1:]
		a.removeQueueItemDB(view.id, next.ID)
		a.startTurn(view, next.Text, next.Attachments, false, model, next.FileRefs...)
		return
	}

	a.startTurn(view, outText, images, false, model, fileRefs...)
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

func newQueueItem(text string, images []llm.Content, fileRefs ...llm.FileAttachment) session.QueueItem {
	seq := nextQueueSeq.Add(1)
	return session.QueueItem{
		ID:          fmt.Sprintf("q-%d-%d", time.Now().UnixNano(), seq),
		Text:        text,
		Attachments: images,
		FileRefs:    append([]llm.FileAttachment(nil), fileRefs...),
		CreatedAt:   time.Now().UnixMilli(),
	}
}

func (a *app) removeQueueItemDB(sid, itemID string) {
	if sid == "" || a.store == nil {
		return
	}
	store, update := a.store, a.update
	a.submitQueueDB(func() {
		if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
			update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
}

func (a *app) persistQueueItem(view *sessionView, item session.QueueItem, prependSteps int) {
	if view.id == "" || a.store == nil {
		return
	}
	store, update, sid := a.store, a.update, view.id
	a.submitQueueDB(func() {
		saved, err := store.Enqueue(context.Background(), sid, item)
		if err == nil && prependSteps > 0 {
			err = store.MoveQueueItem(context.Background(), sid, saved.ID, -prependSteps)
		}
		if update == nil {
			return
		}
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

func (a *app) enqueueToView(view *sessionView, text string, images []llm.Content, fileRefs ...llm.FileAttachment) {
	item := newQueueItem(text, images, fileRefs...)
	view.queue = append(view.queue, item)
	a.persistQueueItem(view, item, 0)
}

func (a *app) prependToQueue(view *sessionView, item session.QueueItem) {
	if view == nil {
		return
	}
	if item.ID == "" {
		item = newQueueItem(item.Text, item.Attachments, item.FileRefs...)
	}
	view.queue = append([]session.QueueItem{item}, view.queue...)
	a.persistQueueItem(view, item, len(view.queue))
}

func (a *app) takeQueueItem(view *sessionView, itemID string) (session.QueueItem, bool) {
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			picked := view.queue[i]
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			a.removeQueueItemDB(view.id, itemID)
			return picked, true
		}
	}
	return session.QueueItem{}, false
}

func (a *app) removeQueueItem(view *sessionView, itemID string) {
	a.takeQueueItem(view, itemID)
}

func (a *app) editQueueItem(c *ui.Context, view *sessionView, itemID string) {
	picked, ok := a.takeQueueItem(view, itemID)
	if !ok {
		return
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
	picked, ok := a.takeQueueItem(view, itemID)
	if !ok {
		return
	}
	if view.cancel != nil {
		view.pendingSendNow = &picked
		view.cancel()
		return
	}
	a.startTurn(view, picked.Text, picked.Attachments, false, model, picked.FileRefs...)
}
