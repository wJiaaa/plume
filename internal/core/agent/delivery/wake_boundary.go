// wake_boundary.go 实现 CollabHub 的三段式边界投递协议（Claim / Ack / Restore）、
// 送流前 Mode Parity TOCTOU 二次复核、尾部 16 条幂等去重注入（InjectBatch）、作废过滤与回调动态绑定。
// 核心入口：ClaimMode、CollabHubCallbacks、Claim、Ack、Restore、InjectBatch、InvalidateItem、InvalidateChild、ReadyCount。
package delivery

import (
	"context"
	"errors"
	"strings"
	"time"

	"plume/internal/core/session"
)

const injectBatchDedupTailLimit = 16

// ClaimMode 标识从 CollabHub 领取协作投递批次的四个执行时机。
type ClaimMode uint8

const (
	// ClaimTurnStart 轮首领取：合并取出 held 与 ready（仍对未受信来信做实时 Parity 复核），不消耗链配额。
	ClaimTurnStart ClaimMode = iota
	// ClaimStep 步间领取：仅取出 ready（实时 Parity 复核），不消耗链配额。
	ClaimStep
	// ClaimTurnEnd 轮末续跑领取：仅取出 ready（实时 Parity 复核 + 因果链 10 次唤醒配额）。
	ClaimTurnEnd
	// ClaimWake 空闲自动唤醒领取：仅取出 ready（实时 Parity 复核 + 因果链 10 次唤醒配额）。
	ClaimWake
)

// CollabHubCallbacks 用于在运行时装配期动态绑定协作中枢的唤醒与链配额回调（线程安全）。
// 信件状态变更统一走 LetterLedger.SetOnChange，此处不再重复分发 OnLetterHeld/OnLetterClosed。
type CollabHubCallbacks struct {
	OnWake             func(sessionID string, kind ReadyKind)
	OnAutoWakeLimitHit func(sessionID string)
}

// SetCallbacks 线程安全地替换协作中枢的唤醒与限流回调（全零结构用于解绑清空）。
func (h *CollabHub) SetCallbacks(cb CollabHubCallbacks) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.opts.OnWake = cb.OnWake
	h.opts.OnAutoWakeLimitHit = cb.OnAutoWakeLimitHit
	h.mu.Unlock()
}

// InvalidateItem 将指定条目标记作废，立即从聚批、就绪与暂存队列移除；itemID 也可以是派出该任务的工具调用 ID。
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

// Claim 按指定时机从 CollabHub 领取一批协作投递项，并在送流前最后一刻对所有未标记 Trusted 的来信执行
// Mode Parity 实时二次复核（封堵 400ms 聚批窗或 held 期间收件会话切至 full 档的 TOCTOU 窗口）：
//   - 被复核为 VerdictAwait 的来信当场剥离出批次并迁至 LetterAwaiting("mode_upgraded")，绝不留在 Hub 队列；
//   - 被复核为 VerdictRefuse 的来信剥离并迁至 LetterRefused("refused_by_policy")；
//   - Claim 绝不提前标 LetterRead，调用方必须在成功落盘 sessions.db 后调用 Ack(batch) 提交确认。
func (h *CollabHub) Claim(sessionID string, mode ClaimMode, currentPolicy InboundPolicy, currentToMode string) (Batch, bool) {
	sid := strings.TrimSpace(sessionID)
	if h == nil || sid == "" {
		return Batch{}, false
	}
	effPolicy := NormalizeInboundPolicy(string(currentPolicy))

	h.mu.Lock()
	s := h.slots[sid]
	if h.closed || s == nil || s.closed {
		h.mu.Unlock()
		return Batch{}, false
	}

	var rawItems []ReadyItem
	if mode == ClaimTurnStart {
		if len(s.held) > 0 {
			rawItems = append(rawItems, s.held...)
			s.held = nil
		}
		if !s.stopped && len(s.ready) > 0 {
			rawItems = append(rawItems, s.ready...)
			s.ready = nil
		}
	} else {
		if s.stopped {
			moved := moveSurvivorsToHeld(s)
			h.mu.Unlock()
			h.markLettersHeld(collectLetters(moved), "session_stopped")
			return Batch{}, false
		}
		if len(s.ready) > 0 {
			rawItems = s.ready
			s.ready = nil
			if mode == ClaimWake {
				// 反正要开新一轮，把停止或重启时扣下的任务结果一起带上，不用等用户开口。
				rawItems = append(takeHeldTaskReports(s), rawItems...)
			}
		}
	}
	if len(rawItems) == 0 {
		h.mu.Unlock()
		return Batch{}, false
	}

	kept, awaitLetters, refuseLetters := filterItemsByInboundParity(rawItems, effPolicy, currentToMode)
	ledger := h.opts.Ledger
	if len(kept) == 0 {
		h.mu.Unlock()
		applyClaimParityTransitions(ledger, awaitLetters, refuseLetters)
		return Batch{}, false
	}

	cand := Batch{SessionID: sid, Items: kept}
	cand.RebuildText()

	if chainKey, metered := wakeQuotaKey(mode, cand); metered {
		if !cand.HasOther && !hasWakeableAuto(cand.Items) {
			s.held = append(cand.Items, s.held...)
			h.mu.Unlock()
			applyClaimParityTransitions(ledger, awaitLetters, refuseLetters)
			return Batch{}, false
		}
		if h.chainCountLocked(chainKey) >= AutoWakeLimit {
			s.held = append(cand.Items, s.held...)
			heldLetters := collectLetters(cand.Items)
			limitHit := h.markChainNotifiedLocked(chainKey, sid)
			onLimit := h.opts.OnAutoWakeLimitHit
			h.mu.Unlock()
			applyClaimParityTransitions(ledger, awaitLetters, refuseLetters)
			h.markLettersHeld(heldLetters, "chain_quota")
			if limitHit && onLimit != nil {
				onLimit(sid)
			}
			return Batch{}, false
		}
		h.incChainCountLocked(chainKey)
		cand.wakeCounted = true
		cand.wakeChain = chainKey
	}

	h.markInflightLocked(cand.Items, true)
	h.mu.Unlock()
	applyClaimParityTransitions(ledger, awaitLetters, refuseLetters)
	return cand, true
}

func filterItemsByInboundParity(items []ReadyItem, policy InboundPolicy, toMode string) (kept []ReadyItem, awaiting []PeerLetter, refused []PeerLetter) {
	kept = make([]ReadyItem, 0, len(items))
	for _, it := range items {
		if it.Kind != ReadyLetter || it.Letter == nil || it.Letter.Trusted {
			kept = append(kept, it)
			continue
		}
		verdict := DecideInbound(policy, it.Letter.FromMode, toMode)
		switch verdict {
		case VerdictAwait:
			awaiting = append(awaiting, *it.Letter)
		case VerdictRefuse:
			refused = append(refused, *it.Letter)
		default:
			kept = append(kept, it)
		}
	}
	return kept, awaiting, refused
}

func applyClaimParityTransitions(ledger *LetterLedger, awaiting, refused []PeerLetter) {
	if ledger == nil {
		return
	}
	for _, l := range awaiting {
		ledger.Transition(l.ID, LetterAwaiting, "mode_upgraded")
	}
	for _, l := range refused {
		ledger.Transition(l.ID, LetterRefused, "refused_by_policy")
	}
}

// Ack 在批次成功落盘 sessions.db 后提交确认：结清任务结果的待送标记，将批次内全部互通来信按显式状态机迁至 LetterRead，
// 并向 CauseTracker.NoteRead 登记本轮实际已读的来信溯源列表。
func (h *CollabHub) Ack(b Batch) {
	if h == nil || b.Empty() {
		return
	}
	h.mu.Lock()
	h.markInflightLocked(b.Items, false)
	ledger, tasks, causes := h.opts.Ledger, h.opts.Tasks, h.opts.Causes
	h.mu.Unlock()
	settleTaskReports(tasks, b.Items)

	letters := collectLetters(b.Items)
	if len(letters) == 0 {
		return
	}

	peerMeta := make([]session.RecordPeerLetter, 0, len(letters))
	for _, l := range letters {
		lid := strings.TrimSpace(l.ID)
		if ledger != nil && lid != "" {
			ledger.Transition(lid, LetterRead, "")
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

// Restore 将已 Claim 但未完成落盘或遭远端拒收的批次归还队列，并回滚该批次预占的因果链唤醒计数：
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
	h.markInflightLocked(b.Items, false)
	if b.wakeCounted {
		h.decChainCountLocked(b.wakeChain)
	}
	if toHeld || s.stopped {
		var kept []ReadyItem
		for _, it := range b.Items {
			if s.stopped && !it.survivesStop() {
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

// InjectBatch 按「尾部 16 条幂等去重 → 落盘 sessions.db → Ack 结清」原子序注入批次：
// 若崩溃发生在 AppendRecord 之后、Ack 写盘之前，重启后再次注入会通过 store.RecordsTail(16) 识别已落盘的来信与任务结果，
// 跳过重复写库并照常完成 Ack，收敛为恰好一次语义；写盘失败或 ctx 取消时自动 Restore 回 held 保信。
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

	writeCtx := context.Background()
	if ctx != nil {
		writeCtx = context.WithoutCancel(ctx)
	}

	toPersist := b
	if hasInjectKeys(b.Items) {
		if tail, tErr := store.RecordsTail(writeCtx, sid, injectBatchDedupTailLimit); tErr == nil && len(tail) > 0 {
			seen := make(map[string]session.Record)
			for _, rec := range tail {
				for _, key := range recordInjectKeys(rec) {
					seen[key] = rec
				}
			}
			if len(seen) > 0 {
				var remaining []ReadyItem
				var matchedRec session.Record
				hasMatched := false
				for _, it := range b.Items {
					if prevRec, dup := seen[it.injectKey()]; dup {
						matchedRec = prevRec
						hasMatched = true
						continue
					}
					remaining = append(remaining, it)
				}
				if len(remaining) == 0 && hasMatched {
					if hub != nil {
						hub.Ack(b)
					}
					return matchedRec, matchedRec.Seq, nil
				}
				if len(remaining) < len(b.Items) {
					toPersist = Batch{SessionID: sid, Items: remaining}
					toPersist.RebuildText()
				}
			}
		}
	}

	now := time.Now()
	if hub != nil {
		now = hub.now()
	}
	rec := toPersist.Record(midTurn, now)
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
