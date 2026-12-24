// wake_boundary.go 实现 CollabHub 的三段式边界投递协议（Claim / Ack / Restore）、
// 先落盘后确认注入原语（InjectBatch）、作废过滤与唤醒回调动态绑定。
// 核心入口：ClaimMode、CollabHubCallbacks、Claim、Ack、Restore、InjectBatch、InvalidateItem、InvalidateChild、ReadyCount。
package delivery

import (
	"context"
	"errors"
	"strings"
	"time"

	"plume/internal/core/session"
)

// ClaimMode 标识从 CollabHub 领取协作投递批次的四个执行时机。
type ClaimMode uint8

const (
	// ClaimTurnStart 轮首领取：合并取出 held 与 ready，不消耗自动唤醒配额。
	ClaimTurnStart ClaimMode = iota
	// ClaimStep 步间领取：仅取出 ready，不消耗自动唤醒配额。
	ClaimStep
	// ClaimTurnEnd 轮末续跑领取：仅取出 ready，纯自动项受自动唤醒上限约束。
	ClaimTurnEnd
	// ClaimWake 空闲自动唤醒领取：仅取出 ready，纯自动项受自动唤醒上限约束。
	ClaimWake
)

// CollabHubCallbacks 用于在运行时装配期动态绑定协作中枢的唤醒与上限回调（线程安全）。
// 信件状态变更统一走 LetterLedger.SetOnChange，此处不再重复分发 OnLetterHeld/OnLetterClosed。
type CollabHubCallbacks struct {
	OnWake             func(sessionID string, kind ReadyKind)
	OnAutoWakeLimitHit func(sessionID string)
}

// SetCallbacks 线程安全地替换协作中枢的唤醒与限流回调（非零字段覆盖原值；全零结构用于解绑清空）。
func (h *CollabHub) SetCallbacks(cb CollabHubCallbacks) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.opts.OnWake = cb.OnWake
	h.opts.OnAutoWakeLimitHit = cb.OnAutoWakeLimitHit
	h.mu.Unlock()
}

// InvalidateItem 将指定条目标记作废，立即从聚批、就绪与暂存队列移除。
func (h *CollabHub) InvalidateItem(sessionID, itemID string) {
	if h == nil || sessionID == "" || itemID == "" {
		return
	}
	h.mu.Lock()
	if s := h.slots[sessionID]; s != nil {
		s.coalesce = filterOutItemID(s.coalesce, itemID)
		s.ready = filterOutItemID(s.ready, itemID)
		s.held = filterOutItemID(s.held, itemID)
	}
	h.mu.Unlock()
}

// InvalidateChild 将指定子任务/子会话的回报从聚批、就绪与暂存队列中移除。
func (h *CollabHub) InvalidateChild(sessionID, childID string) {
	if h == nil || sessionID == "" || childID == "" {
		return
	}
	h.mu.Lock()
	if s := h.slots[sessionID]; s != nil {
		s.coalesce = filterOutChildID(s.coalesce, childID)
		s.ready = filterOutChildID(s.ready, childID)
		s.held = filterOutChildID(s.held, childID)
	}
	h.mu.Unlock()
}

// Claim 按指定时机从 CollabHub 领取一批协作投递项，但绝不提前将账本标为 LetterRead；
// 调用方必须在成功落盘 sessions.db 后调用 Ack(batch) 提交确认，或在落盘失败/远端拒收时调用 Restore 归还。
// currentToMode 预留供 Phase 2 Mode Parity 实时权限二次复核无缝接入。
func (h *CollabHub) Claim(sessionID string, mode ClaimMode, currentToMode string) (Batch, bool) {
	_ = currentToMode
	sid := strings.TrimSpace(sessionID)
	if h == nil || sid == "" {
		return Batch{}, false
	}

	h.mu.Lock()
	s := h.slots[sid]
	if h.closed || s == nil || s.closed {
		h.mu.Unlock()
		return Batch{}, false
	}

	if mode == ClaimTurnStart {
		var items []ReadyItem
		if len(s.held) > 0 {
			items = append(items, s.held...)
			s.held = nil
		}
		if !s.stopped && len(s.ready) > 0 {
			items = append(items, s.ready...)
			s.ready = nil
		}
		h.mu.Unlock()
		if len(items) == 0 {
			return Batch{}, false
		}
		b := Batch{SessionID: sid, Items: items}
		b.RebuildText()
		return b, true
	}

	if s.stopped {
		moved := moveNonOtherToHeld(s)
		h.mu.Unlock()
		h.markLettersHeld(collectLetters(moved), "session_stopped")
		return Batch{}, false
	}
	if len(s.ready) == 0 {
		h.mu.Unlock()
		return Batch{}, false
	}

	cand := Batch{SessionID: sid, Items: s.ready}
	s.ready = nil
	cand.RebuildText()

	if (mode == ClaimTurnEnd || mode == ClaimWake) && !cand.HasOther && (cand.HasLetter || cand.HasSpawned) {
		if !hasWakeableAuto(cand.Items) {
			s.held = append(cand.Items, s.held...)
			h.mu.Unlock()
			return Batch{}, false
		}
		if s.autoWakeCount >= AutoWakeLimit {
			s.held = append(cand.Items, s.held...)
			heldLetters := collectLetters(cand.Items)
			limitHit := false
			if !s.limitNotified {
				s.limitNotified = true
				limitHit = true
			}
			onLimit := h.opts.OnAutoWakeLimitHit
			h.mu.Unlock()
			h.markLettersHeld(heldLetters, "auto_wake_limit")
			if limitHit && onLimit != nil {
				onLimit(sid)
			}
			return Batch{}, false
		}
		s.autoWakeCount++
		cand.wakeCounted = true
	}

	h.mu.Unlock()
	return cand, true
}

// Ack 在批次成功落盘 sessions.db 后提交确认：将批次内全部互通来信在账本标为 LetterRead，
// 并向 CauseTracker.NoteRead 登记本轮实际已读的来信溯源列表。
func (h *CollabHub) Ack(b Batch) {
	if h == nil || b.Empty() {
		return
	}
	letters := collectLetters(b.Items)
	if len(letters) == 0 {
		return
	}
	h.mu.Lock()
	ledger, causes := h.opts.Ledger, h.opts.Causes
	h.mu.Unlock()

	peerMeta := make([]session.RecordPeerLetter, 0, len(letters))
	for _, l := range letters {
		lid := strings.TrimSpace(l.ID)
		if ledger != nil && lid != "" {
			ledger.SetFate(lid, LetterRead, "")
		}
		peerMeta = append(peerMeta, session.RecordPeerLetter{
			LetterID:      lid,
			FromSessionID: strings.TrimSpace(l.FromSessionID),
			FromLabel:     strings.TrimSpace(l.FromLabel),
		})
	}
	if causes != nil && strings.TrimSpace(b.SessionID) != "" {
		causes.NoteRead(b.SessionID, peerMeta...)
	}
}

// Restore 将已 Claim 但未完成落盘或遭远端拒收的批次归还队列：
// toHeld=true（或目标会话已处于停止态）时归还至 held 队列并更新账本为 LetterHeld；
// toHeld=false 且未停止时归还至 ready 队首等待本轮结束后消费，不重复触发 OnWake。
func (h *CollabHub) Restore(b Batch, toHeld bool, reason string) {
	sid := strings.TrimSpace(b.SessionID)
	if h == nil || sid == "" || b.Empty() {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	s := h.slotLocked(sid)
	if s.closed {
		h.mu.Unlock()
		return
	}
	if b.wakeCounted && s.autoWakeCount > 0 {
		s.autoWakeCount--
	}
	if toHeld || s.stopped {
		var kept []ReadyItem
		for _, it := range b.Items {
			if s.stopped && it.Kind == ReadyOther {
				continue
			}
			kept = append(kept, it)
		}
		if len(kept) == 0 {
			h.mu.Unlock()
			return
		}
		s.held = append(kept, s.held...)
		effReason := strings.TrimSpace(reason)
		if effReason == "" {
			if s.stopped {
				effReason = "session_stopped"
			} else {
				effReason = "turn_aborted"
			}
		}
		letters := collectLetters(kept)
		h.mu.Unlock()
		h.markLettersHeld(letters, effReason)
		return
	}
	s.ready = append(append([]ReadyItem(nil), b.Items...), s.ready...)
	h.mu.Unlock()
}

// InjectBatch 按「先落盘、后确认」原子序将已领取的批次写入 sessions.db：
// 仅当 store.AppendRecord 成功后才调用 hub.Ack(b) 标为 LetterRead 并登记 CauseTracker.NoteRead；
// 若 ctx 已取消或写盘失败，则自动调用 hub.Restore(b, true, ...) 保信回 held 队列，杜绝假已读与丢信。
func InjectBatch(ctx context.Context, store *session.Store, hub *CollabHub, b Batch, midTurn bool) (session.Record, int, error) {
	if b.Empty() {
		return session.Record{}, -1, nil
	}
	if ctx != nil && ctx.Err() != nil {
		if hub != nil {
			hub.Restore(b, true, "turn_aborted")
		}
		return session.Record{}, -1, ctx.Err()
	}
	sid := strings.TrimSpace(b.SessionID)
	if store == nil || sid == "" {
		if hub != nil {
			hub.Restore(b, true, "store_unavailable")
		}
		return session.Record{}, -1, errors.New("delivery: session store and sessionID are required")
	}

	now := time.Now()
	if hub != nil {
		now = hub.now()
	}
	rec := b.Record(midTurn, now)
	writeCtx := context.Background()
	if ctx != nil {
		writeCtx = context.WithoutCancel(ctx)
	}
	seq, err := store.AppendRecord(writeCtx, sid, rec)
	if err != nil {
		if hub != nil {
			hub.Restore(b, true, "persist_failed")
		}
		return session.Record{}, -1, err
	}
	rec.Seq = seq
	if hub != nil {
		hub.Ack(b)
	}
	return rec, seq, nil
}

// ReadyCount 返回指定会话当前已出聚批窗口、等待边界领取的就绪条目数。
func (h *CollabHub) ReadyCount(sessionID string) int {
	if h == nil || sessionID == "" {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.slots[sessionID]; s != nil {
		return len(s.ready)
	}
	return 0
}
