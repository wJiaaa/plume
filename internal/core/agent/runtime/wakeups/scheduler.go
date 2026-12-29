// scheduler.go 实现基于墙上时钟的唤醒扫描循环、3 天过期淘汰、防叠发跳过计数与送达报文拼装。
package wakeups

import (
	"fmt"
	"strings"
	"time"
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
	if m.fireFn != nil {
		for _, ev := range events {
			if m.fireFn(ev) || !ev.Entry.Recurring {
				continue
			}
			// 因为本次投递失败不会启动新轮次以触发 MarkTurnEnded，
			// 所以将仍在排队态的循环 Cron 回退为 phaseIdle 并累计 skipped，避免永久卡死。
			rolledBack := false
			m.mu.Lock()
			for _, it := range m.items[ev.Entry.SessionID] {
				if it.entry.ID == ev.Entry.ID && it.entry.Recurring && it.phase == phaseQueued {
					it.phase = phaseIdle
					it.skipped++
					rolledBack = true
					break
				}
			}
			m.mu.Unlock()
			if rolledBack {
				m.notify(ev.Entry.SessionID)
			}
		}
	}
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
