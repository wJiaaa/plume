// scheduler.go 实现基于墙上时钟的唤醒扫描循环、3 天过期淘汰、防叠发跳过计数、一次性投递有界退避重试与送达报文拼装。
package wakeups

import (
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	maxOneShotRetries       = 3
	oneShotRetryBaseBackoff = time.Minute
)

// PollNow 立即按当前墙上时间执行一次扫描触发（由定时循环与单测共用）。
func (m *Manager) PollNow() {
	now := m.nowFn()
	var events []FireEvent
	var changedSessions []string

	m.mu.Lock()
	for sid, list := range m.items {
		kept := make([]*wakeItem, 0, len(list))
		sessChanged := false
		for _, it := range list {
			// 休眠醒来已超有效期 + 60s 宽限：直接作废不补发。
			if !it.entry.ExpiresAt.IsZero() && now.After(it.entry.ExpiresAt.Add(CronFirstMinOffset)) {
				sessChanged = true
				continue
			}
			if now.Before(it.entry.NextAt) {
				kept = append(kept, it)
				continue
			}
			if it.phase == phaseDispatching {
				// 一次性唤醒正在并发投递中，保持占位但不误计 skipped。
				kept = append(kept, it)
				continue
			}
			// 防叠发：上一次触发所开轮次未结束前跳过并累计 skipped。
			if it.phase != phaseIdle {
				it.skipped++
				sessChanged = true
				if it.entry.Recurring && it.spec != nil {
					if nextAt, ok := it.spec.Next(now.Add(time.Second), it.entry.ExpiresAt); ok {
						it.entry.NextAt = nextAt
						kept = append(kept, it)
					}
				} else {
					kept = append(kept, it)
				}
				continue
			}

			skipped := it.skipped
			it.skipped = 0
			sessChanged = true
			events = append(events, buildFireEvent(it.entry, skipped))

			if it.entry.Recurring && it.spec != nil {
				if nextAt, ok := it.spec.Next(now.Add(time.Second), it.entry.ExpiresAt); ok {
					it.entry.NextAt = nextAt
					it.phase = phaseQueued
					kept = append(kept, it)
				}
			} else if m.fireFn != nil {
				// 投递结果返回前以 phaseDispatching 占位，防止并发重复触发，
				// 并确保并发 Delete/CancelSession/ForgetSession/CancelCalls 能移除它而阻止失败重试复活。
				it.phase = phaseDispatching
				kept = append(kept, it)
			}
		}
		if len(kept) == 0 {
			delete(m.items, sid)
		} else {
			m.items[sid] = kept
		}
		if sessChanged {
			changedSessions = append(changedSessions, sid)
		}
	}
	m.mu.Unlock()

	for _, sid := range changedSessions {
		m.notify(sid)
	}
	m.dispatchFireEvents(events)
}

func (m *Manager) dispatchFireEvents(events []FireEvent) {
	if m.fireFn == nil {
		return
	}
	for _, ev := range events {
		if m.fireFn(ev) {
			if !ev.Entry.Recurring {
				m.completeOneShotDelivery(ev.Entry)
			}
			continue
		}
		if ev.Entry.Recurring {
			m.rollbackRecurringDelivery(ev.Entry)
		} else {
			m.handleOneShotDeliveryFailure(ev.Entry)
		}
	}
}

func (m *Manager) completeOneShotDelivery(ent Entry) {
	removed := false
	m.mu.Lock()
	for i, it := range m.items[ent.SessionID] {
		if it.entry.ID == ent.ID && !it.entry.Recurring && it.phase == phaseDispatching {
			m.removeItemLocked(ent.SessionID, i)
			removed = true
			break
		}
	}
	m.mu.Unlock()
	if removed {
		m.notify(ent.SessionID)
	}
}

func (m *Manager) rollbackRecurringDelivery(ent Entry) {
	// 因为本次投递失败不会启动新轮次以触发 MarkTurnEnded，
	// 所以将仍在排队态的循环 Cron 回退为 phaseIdle 并累计 skipped，避免永久卡死。
	rolledBack := false
	m.mu.Lock()
	for _, it := range m.items[ent.SessionID] {
		if it.entry.ID == ent.ID && it.entry.Recurring && it.phase == phaseQueued {
			it.phase = phaseIdle
			it.skipped++
			rolledBack = true
			break
		}
	}
	m.mu.Unlock()
	if rolledBack {
		m.notify(ent.SessionID)
	}
}

func (m *Manager) handleOneShotDeliveryFailure(ent Entry) {
	retryNow := m.nowFn()
	var (
		changed bool
		dropped bool
		retries int
		expired bool
	)

	m.mu.Lock()
	for i, it := range m.items[ent.SessionID] {
		if it.entry.ID != ent.ID || it.entry.Recurring || it.phase != phaseDispatching {
			continue
		}
		if m.closed {
			m.removeItemLocked(ent.SessionID, i)
			break
		}
		nextRetry := it.retries + 1
		expired = !it.entry.ExpiresAt.IsZero() && !retryNow.Before(it.entry.ExpiresAt)
		if nextRetry > maxOneShotRetries || expired {
			retries = it.retries
			m.removeItemLocked(ent.SessionID, i)
			dropped = true
			changed = true
			break
		}
		retryAt := retryNow.Add(oneShotRetryBackoff(nextRetry))
		if !it.entry.ExpiresAt.IsZero() && retryAt.After(it.entry.ExpiresAt) {
			retryAt = it.entry.ExpiresAt
		}
		it.retries = nextRetry
		it.entry.NextAt = retryAt
		it.phase = phaseIdle
		changed = true
		break
	}
	m.mu.Unlock()

	if dropped {
		log.Printf("plume: wakeups dropping one-shot %s (session=%s kind=%s) after %d/%d retries (expired=%v)",
			ent.ID, ent.SessionID, ent.Kind, retries, maxOneShotRetries, expired)
	}
	if changed {
		m.notify(ent.SessionID)
	}
}

func (m *Manager) removeItemLocked(sessionID string, idx int) {
	list := m.items[sessionID]
	if len(list) <= 1 {
		delete(m.items, sessionID)
		return
	}
	m.items[sessionID] = append(list[:idx], list[idx+1:]...)
}

func oneShotRetryBackoff(retry int) time.Duration {
	if retry <= 1 {
		return oneShotRetryBaseBackoff
	}
	return oneShotRetryBaseBackoff << (retry - 1)
}

// Close 停止后台墙上时钟协程并等待退出，确保零协程泄漏。
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopCh)
	m.mu.Unlock()
	<-m.doneCh
}

func (m *Manager) loop() {
	defer close(m.doneCh)
	ticker := time.NewTicker(m.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.PollNow()
		}
	}
}

func buildFireEvent(ent Entry, skipped int) FireEvent {
	var b strings.Builder
	fmt.Fprintf(&b, "<scheduled_wakeup id=%q kind=%q reason=%q", ent.ID, string(ent.Kind), ent.Reason)
	if ent.CronExpr != "" {
		fmt.Fprintf(&b, " cron=%q", ent.CronExpr)
	}
	if skipped > 0 {
		fmt.Fprintf(&b, " skipped=%q", fmt.Sprintf("%d", skipped))
	}
	b.WriteString(">\n")
	if skipped > 0 {
		fmt.Fprintf(&b, "[Note: %d earlier trigger(s) were skipped because the previous triggered turn was still running.]\n", skipped)
	}
	b.WriteString(ent.Prompt)
	b.WriteString("\n</scheduled_wakeup>")
	return FireEvent{Entry: ent, Payload: b.String()}
}
