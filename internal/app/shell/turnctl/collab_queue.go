// collab_queue.go 负责协作父会话排队项的立即派发与两阶段容错转交子会话，
// 以 itemID 与操作代际隔离目标受理与来源持久化清理，防止重复发送、迟到回滚复活与误删新项。
package turnctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// ErrTransferSourceCleanupFailed 表示消息已被目标子会话受理，但清理来源父会话持久化队列失败；
// 重试同一 (parentID, childID, itemID) 时仅补清来源队列，严禁向目标子会话重复发送。
var ErrTransferSourceCleanupFailed = errors.New("queue item delivered to target, but source cleanup failed")

type pendingQueueTransfer struct {
	childID string
	item    session.QueueItem
}

func findQueueItemCopy(items []session.QueueItem, itemID string) *session.QueueItem {
	if idx := slices.IndexFunc(items, func(it session.QueueItem) bool { return it.ID == itemID }); idx >= 0 {
		cp := items[idx]
		return &cp
	}
	return nil
}

func (t *Controller) callUISync(ctx context.Context, fn func()) error {
	if t == nil || t.App == nil || t.App.RT == nil {
		return errors.New("host runtime unavailable")
	}
	if !t.App.RT.CallUI(ctx, fn) {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ui dispatch unavailable")
	}
	return nil
}

// SendCollabQueueItemNow 经主线程同步立即派发父会话待发队列中的指定条目；
// 校验条目存在、会话忙碌态与模型可用性，发轮或打断被拒时返回明确错误。
func (t *Controller) SendCollabQueueItemNow(ctx context.Context, parentID, itemID string) error {
	if t == nil || t.App == nil {
		return errors.New("turn controller unavailable")
	}
	pid, iid := strings.TrimSpace(parentID), strings.TrimSpace(itemID)
	if pid == "" || iid == "" {
		return errors.New("parentId and itemId are required")
	}
	ctx = cmp.Or(ctx, context.Background())
	var opErr error
	if err := t.callUISync(ctx, func() {
		a := t.App
		v := a.Views[pid]
		has := func() bool {
			return v != nil && slices.ContainsFunc(v.Queue, func(it session.QueueItem) bool { return it.ID == iid })
		}
		if !has() || v.Disposed || v.Loading || v.Truncating || v.Compacting || v.PendingSendNow != nil {
			opErr = errors.New("parent queue item unavailable or session busy")
			return
		}
		if _, ok := a.ModelForSession(pid); !ok {
			opErr = errors.New("no available model for target session")
			return
		}
		t.SendQueueItemNow(v, iid)
		if has() {
			opErr = errors.New("failed to dispatch queue item immediately")
		}
	}); err != nil {
		return err
	}
	return opErr
}

// TransferCollabQueueItem 将父会话待发队列中的指定条目（保留附件与文件引用）两阶段转交至其子会话：
// 先校验父子归属、目标模型与可用状态，直接消费 SendMessageToViewWithDelivery 的 bool 受理结果；
// 仅在目标受理后移除来源队列项并落盘清理，若来源持久化清理失败则返回 ErrTransferSourceCleanupFailed，
// 后续对同一条目的重试只补清来源、绝不重复向目标发送。
func (t *Controller) TransferCollabQueueItem(ctx context.Context, parentID, childID, itemID string) error {
	if t == nil || t.App == nil {
		return errors.New("turn controller unavailable")
	}
	pid, cid, iid := strings.TrimSpace(parentID), strings.TrimSpace(childID), strings.TrimSpace(itemID)
	if pid == "" || cid == "" || iid == "" {
		return errors.New("parentId, childId, and itemId are required")
	}
	if pid == cid {
		return errors.New("child session must differ from parent session")
	}
	ctx = cmp.Or(ctx, context.Background())
	key := [2]string{pid, iid}

	var store *session.Store
	if t.App.RT != nil && t.App.RT.Data != nil {
		store = t.App.RT.Data.Store
	}

	var child session.Summary
	var childErr error
	if store != nil {
		child, childErr = store.Get(ctx, cid)
		if _, alreadyPending := t.pendingTransfers.Load(key); !alreadyPending && childErr == nil && child.ID == cid && !child.Archived && child.MessageCount > 0 && t.Sessions != nil {
			// 仅对有持久化历史的存量子会话预先完成 SQLite 历史水合，避免直接 EnsureSessionView 抢占空壳视图，同时不给新建空会话增加额外 UI 往返。
			if err := t.Sessions.EnsureSessionLoaded(ctx, cid); err != nil {
				return err
			}
		}
	}
	var pending pendingQueueTransfer
	var source *state.SessionView
	var sourceGen uint64
	var opErr error
	var claimed, readStore bool
	defer func() {
		if !claimed {
			return
		}
		if pending.childID != "" {
			t.pendingTransfers.Store(key, pending)
		} else {
			t.pendingTransfers.Delete(key)
		}
	}()
	deliver := func(item *session.QueueItem) {
		opErr = t.deliverCollabQueueItem(pid, cid, child, item)
		if opErr == nil {
			pending = pendingQueueTransfer{childID: cid, item: *item}
		}
	}
	if err := t.callUISync(ctx, func() {
		// 先独占队列项再读来源；空记录表示正在转交，非空记录仅允许补清。
		raw, loaded := t.pendingTransfers.Swap(key, pendingQueueTransfer{})
		if loaded {
			pending = raw.(pendingQueueTransfer)
			if pending.childID == "" {
				opErr = errors.New("queue item transfer in progress")
				return
			}
			claimed = true
			if pending.childID != cid {
				opErr = errors.New("queue item already transferred to another child session")
				return
			}
			t.clearTransferredItemOnUI(pid, pending.item)
			return
		}
		claimed = true
		if childErr != nil {
			opErr = childErr
			return
		}
		source = t.App.Views[pid]
		if source != nil {
			if source.Disposed || source.Loading {
				opErr = errors.New("parent queue unavailable")
				return
			}
			if item := findQueueItemCopy(source.Queue, iid); item != nil {
				deliver(item)
				return
			}
			sourceGen = source.QueueOpGen
		}
		readStore = true
	}); err != nil {
		return err
	}
	if readStore {
		if store == nil {
			return errors.New("queue item not found")
		}
		// 静态槽位可能直接写库；先排空已提交的队列变更，避免取到刚被移除的旧行。
		var items []session.QueueItem
		if err := t.runQueueTransferDB(ctx, func() error {
			var err error
			items, err = store.ListQueue(ctx, pid)
			return err
		}); err != nil {
			return err
		}
		item := findQueueItemCopy(items, iid)
		if item == nil {
			return errors.New("queue item not found")
		}
		if err := t.callUISync(ctx, func() {
			if t.App.Views[pid] != source || (source != nil && (source.Disposed || source.Loading || source.QueueOpGen != sourceGen)) {
				opErr = errors.New("parent queue changed during transfer")
				return
			}
			deliver(item)
		}); err != nil {
			return err
		}
	}
	if opErr != nil {
		return opErr
	}
	if store != nil {
		accepted := pending.item
		if err := t.runQueueTransferDB(ctx, func() error {
			return store.RemoveTransferredQueueItem(context.WithoutCancel(ctx), pid, accepted)
		}); err != nil {
			return fmt.Errorf("%w: %w", ErrTransferSourceCleanupFailed, err)
		}
	}
	pending = pendingQueueTransfer{}
	return nil
}

// 重载可能恢复尚未删库的来源项，重试只撤下同一条消息。
func (t *Controller) clearTransferredItemOnUI(parentID string, accepted session.QueueItem) {
	v := t.App.Views[parentID]
	if v == nil {
		return
	}
	item := findQueueItemCopy(v.Queue, accepted.ID)
	if item == nil || !item.SameQueuedMessage(accepted) {
		return
	}
	sessionops.RemoveQueueItemMemory(v, item.ID)
	if agent := t.App.RT.Agent; agent != nil {
		agent.DeliveryBus().RemoveSteered(parentID, item.ID)
	}
	t.NotifyQueueChanged()
}

func (t *Controller) deliverCollabQueueItem(pid, cid string, storeChild session.Summary, picked *session.QueueItem) error {
	a := t.App
	if a.RT == nil || a.RT.Agent == nil || isRuntimeClosed(a.RT) {
		return errors.New("turn controller unavailable")
	}
	childSum, foundChild := a.FindSession(cid)
	if !foundChild && storeChild.ID == cid {
		childSum, foundChild = storeChild, true
	}
	if !foundChild || (strings.TrimSpace(childSum.ParentSessionID) != pid && strings.TrimSpace(childSum.ParentID()) != pid) {
		return errors.New("child session does not belong to parent session")
	}
	if childSum.Archived {
		return errors.New("target child session is archived")
	}

	if mdl, err := a.ResolveSessionModel(cid); err != nil {
		return err
	} else if mdl.Id == "" {
		return errors.New("no available model for target session")
	}

	tv := a.Views[cid]
	if tv != nil && (tv.Disposed || tv.Loading || tv.Truncating || tv.Compacting) {
		return errors.New("side-chat session is busy")
	}

	text, atts := deskmedia.RestoreAttachmentsFromMessage(a, &state.ChatMessage{
		Mine:        true,
		Text:        picked.Text,
		DisplayText: picked.DisplayText,
		Images:      picked.Attachments,
		FileRefs:    picked.FileRefs,
	})
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return errors.New("queue item has no content")
	}

	createdTargetView := false
	if tv == nil {
		hasStore := a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil
		if hasStore && childSum.MessageCount > 0 {
			if t.Sessions != nil {
				t.Sessions.ShowSession(cid)
			}
			return errors.New("side-chat session is loading history")
		}
		tv, createdTargetView = a.EnsureSessionView(cid)
	}
	if tv == nil {
		return errors.New("side-chat session view unavailable")
	}
	if !t.SendMessageToViewWithDelivery(tv, false, text, atts, nil, commands.DeliveryDefault, false) {
		if createdTargetView {
			a.DiscardNewSessionView(cid, tv)
		}
		return errors.New("side-chat session rejected forwarded message")
	}

	if srcView := a.Views[pid]; srcView != nil {
		sessionops.RemoveQueueItemMemory(srcView, picked.ID)
	}
	a.RT.Agent.DeliveryBus().RemoveSteered(pid, picked.ID)
	t.NotifyQueueChanged()
	a.Signals.Notify(kit.DomainPanel, kit.DomainChat)
	return nil
}

// StartTurnAs 以显式必填 TurnCause 在主线程启动单轮对话（供子会话与派生会话使用，禁止隐式回退为 CauseHuman）。
func (t *Controller) StartTurnAs(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model state.ComposerModel,
	cause delivery.TurnCause,
	fileRefs ...llm.FileAttachment,
) bool {
	return t.startTurnCore(view, text, images, isContinue, model, cause, nil, turnLaunchMeta{}, fileRefs...)
}

// StartCollabTurn 以 CollabHub 领取的协作唤醒批次在空闲会话上启动自动续跑轮，
// 使用 Batch.Record 作为唯一元数据构造器与 Batch.WakeCause 作为唯一触发因果，且绝不污染人类待发队列。
func (t *Controller) StartCollabTurn(view *state.SessionView, batch delivery.Batch) bool {
	if t == nil || t.App == nil || view == nil || view.Disposed || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting || len(view.Queue) > 0 || batch.Empty() {
		return false
	}
	a := t.App
	if a.RT == nil || a.RT.Agent == nil || isRuntimeClosed(a.RT) {
		return false
	}
	model, err := a.ResolveSessionModel(view.Id)
	if err != nil || model.Id == "" {
		return false
	}
	rec := batch.Record(false, time.Now())
	text := rec.Message.Text()
	if strings.TrimSpace(text) == "" {
		return false
	}
	batchCopy := batch
	meta := turnLaunchMeta{
		origin:      rec.Origin,
		fromPlugin:  rec.FromPlugin,
		peerMeta:    clonePeerMeta(rec.Peer),
		collabBatch: &batchCopy,
	}
	return t.startTurnCore(view, text, nil, false, model, batch.WakeCause(), rec.Delivery, meta)
}

func clonePeerMeta(in *session.RecordPeerMeta) *session.RecordPeerMeta {
	if in == nil || len(in.Letters) == 0 {
		return nil
	}
	return &session.RecordPeerMeta{
		Letters: append([]session.RecordPeerLetter(nil), in.Letters...),
	}
}

func promoteHumanSteer(rt *state.Runtime, sessionID string) {
	if rt != nil && rt.Collab != nil {
		rt.Collab.PromoteHumanSteer(sessionID)
	}
}

func resolveTurnOutcome(res agent.TurnResult, err error) string {
	switch {
	case res.Reply.StopReason == llm.StopAborted || res.Stop.Reason == session.StopReasonAborted:
		return "cancelled"
	case err != nil || res.Reply.StopReason == llm.StopError || res.Stop.Reason == session.StopReasonError:
		return "failed"
	case res.Stop.Reason == session.StopReasonMaxTurns:
		return "max_turns"
	case res.Stop.Reason == session.StopReasonStalled:
		return "stalled"
	case res.Stop.Reason == session.StopReasonInterrupted:
		return "interrupted"
	default:
		return "completed"
	}
}

func finishCollabTurn(ctx context.Context, rt *state.Runtime, store *session.Store, sessionID, turnID, outcome, replyText string) {
	if rt == nil || rt.Collab == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	rt.Collab.FinishTurn(context.WithoutCancel(ctx), delivery.FinishedTurn{
		SessionID: sessionID,
		TurnID:    turnID,
		Outcome:   outcome,
		ReplyText: replyText,
		Store:     store,
	})
}

// 与入队和撤回共用 FIFO。调用方取消等待后，已经受理的清理仍由写队列完成。
func (t *Controller) runQueueTransferDB(ctx context.Context, op func() error) error {
	result := make(chan error, 1)
	if !t.SubmitQueueDB(func() { result <- op() }) {
		return errors.New("queue writer closed")
	}
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
