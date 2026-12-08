// wake_boundary.go 实现 CollabHub 的步骤边界合成消费、钩子返回二次作废重检、中止回退保信与回调动态绑定。
// 核心入口：SetCallbacks、ConsumeBoundary、RestoreHeld、DrainHeld、InvalidateItem、InvalidateChild、HeldCount、ReadyCount。
package delivery

// CollabHubCallbacks 用于在运行时装配期动态绑定协作中枢的唤醒与信件生命周期回调（线程安全）。
type CollabHubCallbacks struct {
	OnWake             func(sessionID string, kind ReadyKind)
	OnAutoWakeLimitHit func(sessionID string)
	OnLetterHeld       func(sessionID string, letters []PeerLetter)
	OnLetterClosed     func(sessionID string, letters []PeerLetter)
}

// SetCallbacks 线程安全地替换协作中枢的唤醒与信件回调（非零字段覆盖原值，供壳层装配期挂载）。
func (h *CollabHub) SetCallbacks(cb CollabHubCallbacks) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if cb.OnWake != nil {
		h.opts.OnWake = cb.OnWake
	}
	if cb.OnAutoWakeLimitHit != nil {
		h.opts.OnAutoWakeLimitHit = cb.OnAutoWakeLimitHit
	}
	if cb.OnLetterHeld != nil {
		h.opts.OnLetterHeld = cb.OnLetterHeld
	}
	if cb.OnLetterClosed != nil {
		h.opts.OnLetterClosed = cb.OnLetterClosed
	}
	h.mu.Unlock()
}

// InvalidateItem 将指定条目标记作废：立即从聚批与就绪队列移除，并在有在途 ConsumeBoundary 钩子时于二次校验阶段剔除。
func (h *CollabHub) InvalidateItem(sessionID, itemID string) {
	if h == nil || sessionID == "" || itemID == "" {
		return
	}
	h.mu.Lock()
	if s := h.slots[sessionID]; s != nil {
		s.coalesce = filterOutItemID(s.coalesce, itemID)
		s.ready = filterOutItemID(s.ready, itemID)
		if s.inFlight > 0 {
			if s.invalidItems == nil {
				s.invalidItems = map[string]bool{}
			}
			s.invalidItems[itemID] = true
		}
	}
	h.mu.Unlock()
}

// InvalidateChild 将指定子任务/子会话的回报标记作废，供并发取消时在二次校验中剔除。
func (h *CollabHub) InvalidateChild(sessionID, childID string) {
	if h == nil || sessionID == "" || childID == "" {
		return
	}
	h.mu.Lock()
	if s := h.slots[sessionID]; s != nil {
		s.coalesce = filterOutChildID(s.coalesce, childID)
		s.ready = filterOutChildID(s.ready, childID)
		if s.inFlight > 0 {
			if s.invalidChildren == nil {
				s.invalidChildren = map[string]bool{}
			}
			s.invalidChildren[childID] = true
		}
	}
	h.mu.Unlock()
}

// ConsumeBoundary 在步骤边界（ending=false）或轮次收尾（ending=true）消费就绪项并拼装为 synthetic 批次。
// 支持 validate 外部校验钩子、钩子返回后的二次作废重检、ending=true 自动唤醒上限计数，以及中止时的自动回退保信。
func (h *CollabHub) ConsumeBoundary(sessionID string, ending bool, validate func(Batch) Batch, onAbortRestore bool) (Batch, bool) {
	if h == nil || sessionID == "" {
		return Batch{}, false
	}
	h.mu.Lock()
	s := h.slots[sessionID]
	if h.closed || s == nil || s.closed || len(s.ready) == 0 {
		h.mu.Unlock()
		return Batch{}, false
	}
	if s.stopped {
		moved := moveNonOtherToHeld(s)
		h.mu.Unlock()
		h.notifyLettersHeld(sessionID, collectLetters(moved), "session_stopped")
		return Batch{}, false
	}
	claimed := s.ready
	s.ready = nil
	startCancelGen := s.cancelGen
	s.inFlight++
	h.mu.Unlock()

	cand := Batch{SessionID: sessionID, Items: claimed}
	cand.RebuildText()
	if validate != nil {
		cand = validate(cand)
		cand.SessionID = sessionID
		cand.RebuildText()
	}

	var (
		heldLetters   []PeerLetter
		heldReason    string
		closedLetters []PeerLetter
		limitHit      bool
		delivered     []PeerLetter
	)

	h.mu.Lock()
	s.inFlight--
	invItems, invChildren := s.invalidItems, s.invalidChildren
	if s.inFlight == 0 {
		s.invalidItems, s.invalidChildren = nil, nil
	}

	if h.closed || s.closed {
		closedLetters = collectLetters(cand.Items)
		h.mu.Unlock()
		h.notifyLettersClosed(sessionID, closedLetters, "session_closed")
		return Batch{}, false
	}
	if s.stopped || s.cancelGen != startCancelGen {
		if onAbortRestore {
			var kept []ReadyItem
			for _, it := range cand.Items {
				if it.Kind != ReadyOther {
					kept = append(kept, it)
				}
			}
			if len(kept) > 0 {
				s.held = append(kept, s.held...)
				heldLetters = collectLetters(kept)
				heldReason = "session_stopped"
			}
		}
		h.mu.Unlock()
		h.notifyLettersHeld(sessionID, heldLetters, heldReason)
		return Batch{}, false
	}

	if len(invItems) > 0 || len(invChildren) > 0 {
		cand.Items = filterInvalidated(cand.Items, invItems, invChildren)
		cand.RebuildText()
	}
	if cand.Empty() {
		h.mu.Unlock()
		return Batch{}, false
	}

	if ending && !cand.HasOther && (cand.HasLetter || cand.HasSpawned) {
		if !hasWakeableAuto(cand.Items) {
			s.held = append(cand.Items, s.held...)
			h.mu.Unlock()
			return Batch{}, false
		}
		if s.autoWakeCount >= AutoWakeLimit {
			s.held = append(cand.Items, s.held...)
			heldLetters = collectLetters(cand.Items)
			heldReason = "auto_wake_limit"
			if !s.limitNotified {
				s.limitNotified = true
				limitHit = true
			}
			onLimit := h.opts.OnAutoWakeLimitHit
			h.mu.Unlock()
			h.notifyLettersHeld(sessionID, heldLetters, heldReason)
			if limitHit && onLimit != nil {
				onLimit(sessionID)
			}
			return Batch{}, false
		}
		s.autoWakeCount++
	}

	delivered = collectLetters(cand.Items)
	h.mu.Unlock()

	if h.opts.Ledger != nil {
		for _, l := range delivered {
			h.opts.Ledger.SetFate(l.ID, LetterRead, "")
		}
	}
	return cand, true
}

// RestoreHeld 在本轮执行中途取消或异常中止时，将已取出但未送达模型的批次放回 held 队列，确保零丢信。
func (h *CollabHub) RestoreHeld(sessionID string, batch Batch) {
	if h == nil || sessionID == "" || batch.Empty() {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	s := h.slotLocked(sessionID)
	if s.closed {
		h.mu.Unlock()
		return
	}
	var restore []ReadyItem
	for _, it := range batch.Items {
		if s.stopped && it.Kind == ReadyOther {
			continue
		}
		restore = append(restore, it)
	}
	if len(restore) == 0 {
		h.mu.Unlock()
		return
	}
	s.held = append(restore, s.held...)
	letters := collectLetters(restore)
	h.mu.Unlock()
	h.notifyLettersHeld(sessionID, letters, "turn_aborted")
}

// RestoreReady 在运行中的外部引擎拒绝中途插话投递时，将批次放回 ready 队首等待本轮结束后由 FinishReply 唤醒；
// 若目标会话已处于停止态，则沿用停止语义丢弃 ReadyOther 并将同级来信/派生汇报转入 held。
func (h *CollabHub) RestoreReady(sessionID string, batch Batch) {
	if h == nil || sessionID == "" || batch.Empty() {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	s := h.slotLocked(sessionID)
	if s.closed {
		h.mu.Unlock()
		return
	}
	if s.stopped {
		var kept []ReadyItem
		for _, it := range batch.Items {
			if it.Kind != ReadyOther {
				kept = append(kept, it)
			}
		}
		if len(kept) == 0 {
			h.mu.Unlock()
			return
		}
		s.held = append(kept, s.held...)
		letters := collectLetters(kept)
		h.mu.Unlock()
		h.notifyLettersHeld(sessionID, letters, "session_stopped")
		return
	}
	s.ready = append(append([]ReadyItem(nil), batch.Items...), s.ready...)
	h.mu.Unlock()
}

// DrainHeld 取出并清空指定会话暂存在 held 队列中的全部项，拼装为排序后的 Batch 返回。
func (h *CollabHub) DrainHeld(sessionID string) Batch {
	if h == nil || sessionID == "" {
		return Batch{}
	}
	h.mu.Lock()
	s := h.slots[sessionID]
	if s == nil || len(s.held) == 0 {
		h.mu.Unlock()
		return Batch{}
	}
	items := s.held
	s.held = nil
	ledger := h.opts.Ledger
	h.mu.Unlock()
	if ledger != nil {
		for _, l := range collectLetters(items) {
			ledger.SetFate(l.ID, LetterRead, "")
		}
	}
	b := Batch{SessionID: sessionID, Items: items}
	b.RebuildText()
	return b
}

// HeldCount 返回指定会话当前暂存在 held 队列中的条目数。
func (h *CollabHub) HeldCount(sessionID string) int {
	if h == nil || sessionID == "" {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.slots[sessionID]; s != nil {
		return len(s.held)
	}
	return 0
}

// ReadyCount 返回指定会话当前已出聚批窗口、等待边界消费的就绪条目数。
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
