// app_queue.go 负责输入框发送调度、异步扩展触发、待发送消息队列管理与截断重跑。
package shell

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"

	"plume/internal/app/state"
)

// send 发一句纯文本，兼容现有测试与快捷调用。
func (a *app) send(text string) {
	a.sendMessage(text, nil, "")
}

// sendFromComposer 提交输入框里的文字、引文与附件；若会话正在跑则排进队列。
func (a *app) sendFromComposer(text string) {
	atts := make([]state.PendingAttachment, len(a.Attachments))
	copy(atts, a.Attachments)
	qs := make([]state.DraftQuote, len(a.Quotes))
	copy(qs, a.Quotes)
	a.Input = ""
	a.Attachments = nil
	a.Quotes = nil
	a.QuotePreviewID = ""
	a.Ac.Open = false
	a.Ac.Items = nil
	a.InputHistoryCursor = -1
	a.InputHistoryBackup = ""
	delete(a.Drafts, a.CurrentID)
	if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
		entry.Draft = state.SessionDraft{}
	}
	if a.CurrentID != "" {
		deskwin.PushDraftToSessionWindow(&a.App, a.CurrentID, "")
	}
	if trimmed := strings.TrimSpace(text); trimmed == "/clear" {
		a.disposeSessionView(a.Draft)
		a.Draft = nil
		a.SyncKeepAwake()
		if a.CurrentID == "" {
			a.showSession("")
		} else {
			a.openSession("")
		}
		return
	}
	if text != "" {
		snap, needsIO := chatcomposer.CaptureComposerExpandSnapshot(&a.App, text)
		if needsIO && a.Update != nil {
			update := a.Update
			rawText := text
			targetID := a.CurrentID
			targetView := a.CurrentView()
			go func() {
				expanded, scanned, cmds, skills := chatcomposer.ExpandComposerTextWithSnapshot(rawText, snap)
				update(func() {
					if scanned {
						chatcomposer.ApplyScannedLocalExtensions(&a.App, snap.ExtKey, cmds, skills)
					}
					if a.CurrentID == targetID {
						a.sendMessageWithQuotes(expanded, atts, qs)
						return
					}
					// 若发送时还在草稿态但期间刚完成 adoptDraft 拿到正式会话 ID，仍投递给原视图避免被吞进空草稿。
					if targetID == "" && targetView != nil && targetView.Id != "" {
						if v := a.Views[targetView.Id]; v != nil {
							a.sendMessageToView(v, false, expanded, atts, qs)
							return
						}
					}
					// 异步展开期间若用户已切换会话，定向投递到原会话，绝不误发到新切入的会话。
					if targetID != "" {
						if view := a.Views[targetID]; view != nil {
							a.sendMessageToView(view, false, expanded, atts, qs)
						}
						return
					}
					// 原先在未保存草稿页且用户已切走：保留展开后内容到新对话草稿。
					if a.Drafts == nil {
						a.Drafts = map[string]state.SessionDraft{}
					}
					if _, occupied := a.Drafts[""]; !occupied {
						a.Drafts[""] = state.SessionDraft{Text: expanded, Attachments: atts, Quotes: qs}
					}
				})
			}()
			return
		}
		expanded, scanned, cmds, skills := chatcomposer.ExpandComposerTextWithSnapshot(text, snap)
		if scanned {
			chatcomposer.ApplyScannedLocalExtensions(&a.App, snap.ExtKey, cmds, skills)
		}
		text = expanded
	}
	a.sendMessageWithQuotes(text, atts, qs)
}

func (a *app) sendMessage(rawText string, atts []state.PendingAttachment, quote string) {
	var qs []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		qs = []state.DraftQuote{{Text: q}}
	}
	a.sendMessageWithQuotes(rawText, atts, qs)
}

func (a *app) sendMessageWithQuotes(rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	a.sendMessageToView(a.CurrentView(), true, rawText, atts, quotes)
}

func (a *app) sendMessageToView(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	outText, images := deskmedia.ComposeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	targetSessionID := a.CurrentID
	if view != nil {
		targetSessionID = view.Id
	}
	model, ok := chatmodelmenu.ModelForSession(&a.App, targetSessionID)
	if !ok || a.Agent == nil {
		return
	}
	if view == nil {
		if !allowCreateDraft {
			return
		}
		view = &state.SessionView{
			GroupExpanded: map[string]bool{},
			QnavHovered:   -1,
		}
		a.Draft = view
		a.ComposerArriveAt = time.Now()
	}
	if view.Loading || view.Truncating {
		return
	}

	// 会话正在跑时：按队列排到本轮之后（有已存会话时持久化到 SQLite）。
	if view.Cancel != nil {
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
	if a.QueueDBCond == nil {
		go fn()
		return
	}
	a.QueueDBMu.Lock()
	if a.QueueDBClosed {
		a.QueueDBMu.Unlock()
		return
	}
	a.QueueDBTasks = append(a.QueueDBTasks, fn)
	a.QueueDBCond.Signal()
	a.QueueDBMu.Unlock()
}

func (a *app) runQueueDBLoop() {
	defer close(a.QueueDBDone)
	for {
		a.QueueDBMu.Lock()
		for len(a.QueueDBTasks) == 0 && !a.QueueDBClosed {
			a.QueueDBCond.Wait()
		}
		if len(a.QueueDBTasks) == 0 && a.QueueDBClosed {
			a.QueueDBMu.Unlock()
			return
		}
		fn := a.QueueDBTasks[0]
		a.QueueDBTasks[0] = nil
		a.QueueDBTasks = a.QueueDBTasks[1:]
		a.QueueDBMu.Unlock()
		fn()
	}
}

func (a *app) closeQueueDBWriter() {
	if a.QueueDBCond == nil {
		return
	}
	a.QueueDBMu.Lock()
	if !a.QueueDBClosed {
		a.QueueDBClosed = true
		a.QueueDBCond.Signal()
	}
	a.QueueDBMu.Unlock()
	<-a.QueueDBDone
}

var nextQueueSeq atomic.Uint64

func (a *app) enqueueToView(view *state.SessionView, text string, images []llm.Content) {
	seq := nextQueueSeq.Add(1)
	item := session.QueueItem{
		ID:          fmt.Sprintf("q-%d-%d", time.Now().UnixNano(), seq),
		Text:        text,
		Attachments: images,
		CreatedAt:   time.Now().UnixMilli(),
	}
	view.Queue = append(view.Queue, item)
	if view.Id == "" || a.Store == nil {
		return
	}
	store, update, sid := a.Store, a.Update, view.Id
	a.submitQueueDB(func() {
		saved, err := store.Enqueue(context.Background(), sid, item)
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.Queue {
				if view.Queue[i].ID == item.ID {
					view.Queue[i] = saved
					break
				}
			}
		})
	})
}

func (a *app) removeQueueItem(view *state.SessionView, itemID string) {
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			view.Queue = append(view.Queue[:i], view.Queue[i+1:]...)
			break
		}
	}
	if view.Id != "" && a.Store != nil {
		store, update, sid := a.Store, a.Update, view.Id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
}

func (a *app) editQueueItem(c *ui.Context, view *state.SessionView, itemID string) {
	var picked *session.QueueItem
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			cp := view.Queue[i]
			picked = &cp
			view.Queue = append(view.Queue[:i], view.Queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.Id != "" && a.Store != nil {
		store, update, sid := a.Store, a.Update, view.Id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	a.PendingDraft = picked.Text
	a.PendingDraftSet = true
	a.PendingFocusEnd = true
	for _, img := range picked.Attachments {
		if img.Type == "image" {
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
	a.InputHandle.Focus(c)
}

func (a *app) moveQueueItem(view *state.SessionView, itemID string, delta int) {
	if delta == 0 {
		return
	}
	idx := -1
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	target := min(max(idx+delta, 0), len(view.Queue)-1)
	if target == idx {
		return
	}
	// 与拖拽预览及 SQLite 保持一致：移出原位并顺移插入目标位，不做跨多格首尾 swap。
	moved := view.Queue[idx]
	rest := make([]session.QueueItem, 0, len(view.Queue)-1)
	rest = append(rest, view.Queue[:idx]...)
	rest = append(rest, view.Queue[idx+1:]...)
	next := make([]session.QueueItem, 0, len(view.Queue))
	next = append(next, rest[:target]...)
	next = append(next, moved)
	next = append(next, rest[target:]...)
	view.Queue = next
	if view.Id != "" && a.Store != nil {
		store, update, sid := a.Store, a.Update, view.Id
		a.submitQueueDB(func() {
			if err := store.MoveQueueItem(context.Background(), sid, itemID, delta); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
}

func (a *app) sendQueueItemNow(view *state.SessionView, itemID string) {
	if view == nil || view.Loading || view.Truncating || view.PendingSendNow != nil {
		return
	}
	model, ok := chatmodelmenu.ModelForSession(&a.App, view.Id)
	if !ok || a.Agent == nil {
		return
	}
	var picked *session.QueueItem
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			cp := view.Queue[i]
			picked = &cp
			view.Queue = append(view.Queue[:i], view.Queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.Id != "" && a.Store != nil {
		store, update, sid := a.Store, a.Update, view.Id
		a.submitQueueDB(func() {
			if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	if view.Cancel != nil {
		view.PendingSendNow = picked
		view.Cancel()
		return
	}
	a.startTurn(view, picked.Text, picked.Attachments, false, model)
}
