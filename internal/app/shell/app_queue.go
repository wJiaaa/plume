// app_queue.go 负责输入框发送调度、斜杠命令与异步扩展触发、待发送消息队列管理与 steer/插发路由。
package shell

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func (a *app) send(text string) { a.sendMessage(text, nil, "") }

// submitComposer 统一处理回车与发送按钮：本地内置命令免模型校验，普通消息按可用态放行。
func (a *app) submitComposer(raw string, later bool, setText func(string)) {
	trimmed := strings.TrimSpace(raw)
	if kit.IsLocalBuiltinSlashCommand(trimmed) || turnhost.IsCompactCommandInput(trimmed) {
		a.sendFromComposerCore(raw, later, setText)
		return
	}
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' &&
		a.AgentRuntime.Plugins != nil && a.AgentRuntime.Plugins.HasSlashCommand(inv.Name) {
		a.sendFromComposerCore(raw, later, setText)
		return
	}
	view := a.CurrentView()
	loading := view != nil && view.Loading
	_, hasModel := a.ActiveModel()
	draft, _ := a.activeDraftStorage()
	if loading || !hasModel || a.Agent == nil || (trimmed == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0) {
		return
	}
	a.sendFromComposerCore(raw, later, setText)
}

func (a *app) sendFromComposer(text string) { a.sendFromComposerWithMode(text, false) }
func (a *app) sendFromComposerWithMode(text string, later bool) {
	a.sendFromComposerCore(text, later, nil)
}

func (a *app) sendFromComposerCore(text string, later bool, setText func(string)) {
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(text)); ok && inv.Trigger == '/' {
		switch inv.Name {
		case "clear":
			chatcomposer.ExecuteBuiltinClear(&a.App, inv.Rest, setText)
			return
		case "commands":
			chatcomposer.ExecuteBuiltinManage(&a.App, inv.Rest, setText)
			return
		case "compact":
			a.executeBuiltinCompact(inv.Rest, setText)
			return
		case "plan":
			turnhost.ExecuteSlashPlan(&a.App, inv.Rest, setText, func(fn func(string)) {
				chatcomposer.ClearComposerDraft(&a.App, fn)
			}, func(task string) {
				a.sendFromComposerCore(task, later, setText)
			})
			return
		default:
			if a.AgentRuntime.Plugins != nil && a.AgentRuntime.Plugins.ExecuteSlashCommand(a.ActiveSessionID(), inv.Name, inv.Rest) {
				chatcomposer.ClearComposerDraft(&a.App, setText)
				return
			}
		}
	}
	if note, ok := turnhost.ParseAtCompactCommand(strings.TrimSpace(text)); ok {
		a.executeBuiltinCompact(note, setText)
		return
	}
	ac := a.activeAc()
	if ac.Expanding {
		return
	}
	draft, _ := a.activeDraftStorage()
	atts := make([]state.PendingAttachment, len(draft.Attachments))
	copy(atts, draft.Attachments)
	qs := make([]state.DraftQuote, len(draft.Quotes))
	copy(qs, draft.Quotes)

	if text != "" {
		snap, needsIO := chatcomposer.CaptureComposerExpandSnapshot(&a.App, text)
		if needsIO && a.Update != nil {
			ac.Expanding = true
			update := a.Update
			targetID := a.CurrentID
			targetView := a.CurrentView()
			initialInput := draft.Input
			savedRaw := text
			go func() {
				res := chatcomposer.ExpandComposerTextWithSnapshot(savedRaw, snap)
				update(func() {
					chatcomposer.FinishAsyncComposerSend(&a.App, snap.ExtKey, targetID, targetView, initialInput, atts, qs, later, res)
				})
			}()
			return
		}
		res := chatcomposer.ExpandComposerTextWithSnapshot(text, snap)
		if res.Scanned {
			chatcomposer.ApplyScannedLocalExtensions(&a.App, snap.ExtKey, res.Cmds, res.Skills)
		}
		if res.ErrMsg != "" {
			a.PushToast(ui.Toast{Title: res.ErrMsg, Type: "error"})
			return
		}
		chatcomposer.ClearComposerDraft(&a.App, setText)
		a.sendMessageToViewWithDelivery(a.CurrentView(), true, res.Text, atts, qs, res.Deliver, later)
		return
	}
	chatcomposer.ClearComposerDraft(&a.App, setText)
	a.sendMessageToViewWithDelivery(a.CurrentView(), true, "", atts, qs, commands.DeliveryDefault, later)
}

func (a *app) sendMessageWithQuotes(rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	a.sendMessageToView(a.CurrentView(), true, rawText, atts, quotes)
}

func (a *app) sendMessageToView(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	a.sendMessageToViewWithDelivery(view, allowCreateDraft, rawText, atts, quotes, commands.DeliveryDefault, false)
}

func (a *app) deliverBackgroundMessageToView(view *state.SessionView, payload string) {
	if view == nil {
		return
	}
	sessionops.MarkBackgroundWakeCause(&a.App, view.Id)
	a.sendMessageToViewWithDeliveryCore(view, false, payload, nil, nil, commands.DeliveryFollowUp, false, false)
}

func (a *app) sendMessageToViewWithDelivery(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote, deliver commands.Delivery, later bool) {
	a.sendMessageToViewWithDeliveryCore(view, allowCreateDraft, rawText, atts, quotes, deliver, later, true)
}

func (a *app) sendMessageToViewWithDeliveryCore(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote, deliver commands.Delivery, later bool, isHuman bool) {
	outText, images := deskmedia.ComposeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	fileRefs := state.ExtractFileAttachmentRefs(atts)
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
	if view.Compacting {
		a.PushToast(ui.Toast{Title: locales.CompactBusyError(), Type: "error"})
		return
	}

	// 会话正在跑时：按 Enter（!later）且非显式 followUp 默认推入步骤边界插话队，不再 Cancel 打断当前步；
	// 按 ⌘/Ctrl+Enter（later）或 followUp 才排入本轮之后的普通队列。
	if view.Cancel != nil {
		if !later && deliver != commands.DeliveryFollowUp {
			if isHuman {
				sessionops.MarkHumanSteer(&a.App, targetSessionID)
			}
			a.enqueueSteeredToView(view, outText, images, fileRefs...)
			return
		}
		a.enqueueToView(view, outText, images, fileRefs...)
		return
	}

	if isHuman {
		sessionops.MarkHumanTurnStart(&a.App, targetSessionID)
	}

	// 停机状态且队列非空时：非 steer（或 ⌘+Enter）必须先排到队尾并弹出队首启动，绝不越队抢发，并清 DeliveryBus 防重复投递。
	if len(view.Queue) > 0 && (deliver != commands.DeliverySteer || later) {
		a.enqueueToView(view, outText, images, fileRefs...)
		next := view.Queue[0]
		view.Queue = view.Queue[1:]
		if a.Agent != nil && view.Id != "" {
			a.Agent.DeliveryBus().RemoveSteered(view.Id, next.ID)
		}
		a.removeQueueItemDB(view.Id, next.ID)
		a.startTurn(view, next.Text, next.Attachments, false, model, next.FileRefs...)
		return
	}

	a.startTurn(view, outText, images, false, model, fileRefs...)
}

func newQueueItem(text string, images []llm.Content, fileRefs ...llm.FileAttachment) session.QueueItem {
	return sessionops.NewQueueItem(text, images, fileRefs...)
}

func (a *app) enqueueSteeredToView(view *state.SessionView, text string, images []llm.Content, fileRefs ...llm.FileAttachment) {
	item := newQueueItem(text, images, fileRefs...)
	item.Steered = true
	view.Queue = delivery.InsertSteeredInSlice(view.Queue, item)
	if a.Agent != nil && view.Id != "" {
		a.Agent.DeliveryBus().PushSteered(view.Id, item)
	}
	a.persistQueueItem(view, item, 0)
	a.notifyQueueChanged()
}

func (a *app) enqueueToView(view *state.SessionView, text string, images []llm.Content, fileRefs ...llm.FileAttachment) {
	item := newQueueItem(text, images, fileRefs...)
	view.Queue = append(view.Queue, item)
	a.persistQueueItem(view, item, 0)
	a.notifyQueueChanged()
}

func (a *app) prependToQueue(view *state.SessionView, item session.QueueItem) {
	if view == nil {
		return
	}
	if item.ID == "" {
		steered := item.Steered
		item = newQueueItem(item.Text, item.Attachments, item.FileRefs...)
		item.Steered = steered
	}
	if item.Steered {
		view.Queue = delivery.InsertSteeredInSlice(view.Queue, item)
		if a.Agent != nil && view.Id != "" {
			a.Agent.DeliveryBus().PushSteered(view.Id, item)
		}
		a.persistQueueItem(view, item, 0)
		a.notifyQueueChanged()
		return
	}
	// 维护队首 [0, steeredCount) 全为 Steered 的不变量，普通插首项落在 Steered 段之后。
	steeredCount := 0
	for steeredCount < len(view.Queue) && view.Queue[steeredCount].Steered {
		steeredCount++
	}
	next := make([]session.QueueItem, 0, len(view.Queue)+1)
	next = append(next, view.Queue[:steeredCount]...)
	next = append(next, item)
	next = append(next, view.Queue[steeredCount:]...)
	view.Queue = next
	a.persistQueueItem(view, item, len(view.Queue)-1-steeredCount)
	a.notifyQueueChanged()
}

func (a *app) removeQueueItemMemory(view *state.SessionView, itemID string) {
	sessionops.RemoveQueueItemMemory(view, itemID)
}

func (a *app) takeQueueItem(view *state.SessionView, itemID string) (session.QueueItem, bool) {
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			picked := view.Queue[i]
			view.Queue = append(view.Queue[:i], view.Queue[i+1:]...)
			if a.Agent != nil && view.Id != "" {
				a.Agent.DeliveryBus().RemoveSteered(view.Id, itemID)
			}
			a.removeQueueItemDB(view.Id, itemID)
			a.notifyQueueChanged()
			return picked, true
		}
	}
	return session.QueueItem{}, false
}

func (a *app) removeQueueItem(view *state.SessionView, itemID string) { a.takeQueueItem(view, itemID) }

func (a *app) editQueueItem(c *ui.Context, view *state.SessionView, itemID string) {
	picked, ok := a.takeQueueItem(view, itemID)
	if !ok {
		return
	}
	draft, restoredAtts := deskmedia.RestoreAttachmentsFromMessage(&a.App, &state.ChatMessage{
		Mine: true, Text: picked.Text, DisplayText: picked.DisplayText, Images: picked.Attachments, FileRefs: picked.FileRefs,
	})
	sessionops.RestoreSessionDraft(&a.App, c, view.Id, draft, restoredAtts, true)
}

func (a *app) moveQueueItem(view *state.SessionView, itemID string, delta int) {
	if delta == 0 || view == nil {
		return
	}
	idx, minIdx, movable := delivery.CanMoveItemInSlice(view.Queue, itemID)
	if !movable || idx < 0 {
		return
	}
	target := min(max(idx+delta, minIdx), len(view.Queue)-1)
	if target == idx {
		return
	}
	moved := view.Queue[idx]
	rest := append(append([]session.QueueItem(nil), view.Queue[:idx]...), view.Queue[idx+1:]...)
	view.Queue = append(append(append([]session.QueueItem(nil), rest[:target]...), moved), rest[target:]...)
	if view.Id != "" && a.Store != nil {
		store, update, sid := a.Store, a.Update, view.Id
		a.submitQueueDB(func() {
			if err := store.MoveQueueItem(context.Background(), sid, itemID, delta); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	a.notifyQueueChanged()
}

// promoteQueueItemToSteer 将普通排队项提升为步骤边界插话；子会话或代管来源仅挪到插话段之后、普通项之前（steered=false）。
func (a *app) promoteQueueItemToSteer(view *state.SessionView, itemID string) {
	if view == nil || view.Cancel == nil || itemID == "" {
		return
	}
	allowSteer := true
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			orig := strings.ToLower(strings.TrimSpace(view.Queue[i].Origin))
			if (orig != "" && orig != "user") || strings.TrimSpace(view.Queue[i].ChildID) != "" || strings.TrimSpace(view.Queue[i].FromPlugin) != "" {
				allowSteer = false
			}
			break
		}
	}
	next, promoted, ok := delivery.PromoteInSlice(view.Queue, itemID, allowSteer)
	if !ok {
		return
	}
	view.Queue = next
	view.ListState.ScrollToEnd()
	if allowSteer {
		if a.Agent != nil && view.Id != "" {
			a.Agent.DeliveryBus().PushSteered(view.Id, promoted)
		}
		sessionops.MarkHumanSteer(&a.App, view.Id)
	}
	if view.Id != "" && a.Store != nil {
		store, update, sid, steer := a.Store, a.Update, view.Id, allowSteer
		a.submitQueueDB(func() {
			if err := store.PromoteQueueItem(context.Background(), sid, itemID, steer); err != nil && update != nil {
				update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
			}
		})
	}
	a.notifyQueueChanged()
}

func (a *app) sendQueueItemNow(view *state.SessionView, itemID string) {
	if view == nil || view.Loading || view.Truncating || view.Compacting || view.PendingSendNow != nil {
		return
	}
	model, ok := chatmodelmenu.ModelForSession(&a.App, view.Id)
	if !ok || a.Agent == nil {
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
	// 先原子完成出队、清除 DeliveryBus 残留与删库，再 Cancel 旧轮或直接 startTurn，杜绝临界双重投递竞态。
	picked := view.Queue[idx]
	view.Queue = append(view.Queue[:idx], view.Queue[idx+1:]...)
	if a.Agent != nil && view.Id != "" {
		a.Agent.DeliveryBus().RemoveSteered(view.Id, picked.ID)
	}
	a.removeQueueItemDB(view.Id, picked.ID)
	if view.Cancel != nil {
		sessionops.MarkHumanSteer(&a.App, view.Id)
		cp := picked
		view.PendingSendNow = &cp
		view.Cancel()
	} else {
		sessionops.MarkHumanTurnStart(&a.App, view.Id)
		a.startTurn(view, picked.Text, picked.Attachments, false, model, picked.FileRefs...)
	}
	a.notifyQueueChanged()
}
