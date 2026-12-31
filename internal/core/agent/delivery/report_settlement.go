// report_settlement.go 让子任务结果经投递中心可靠送达：账本登记待送结果，写进父会话后结清，重启后补装回投递中心。
// 核心入口：NewTaskReportID、TaskLedger.PendingReports、TaskLedger.SettleReport、CollabHub.RehydrateReports。
package delivery

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"plume/internal/core/session"
)

// NewTaskReportID 为一次任务结果生成标识。同一任务可以续跑多次，每次完成都要有自己的标识，前后两次结果才不会互相顶掉。
func NewTaskReportID(taskID string) string {
	var b [6]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read 不会返回错误
	return strings.TrimSpace(taskID) + "@" + hex.EncodeToString(b[:])
}

// PendingReports 按完成先后返回已入账、还没写进父会话的任务；parentID 为空时返回全部父会话的。
func (l *TaskLedger) PendingReports(parentID string) []TaskRecord {
	raw := l.ListAll()
	if pid := strings.TrimSpace(parentID); pid != "" {
		raw = l.ListForParent(pid)
	}
	var out []TaskRecord
	for _, rec := range raw {
		if rec.PendingReportID != "" && rec.State.IsTerminal() {
			out = append(out, rec)
		}
	}
	slices.SortStableFunc(out, func(a, b TaskRecord) int { return cmp.Compare(a.FinishedAt, b.FinishedAt) })
	return out
}

// SettleReport 在结果写进父会话后清除待送标记；任务已被续跑（标识不符）时不动新一轮的标记。
func (l *TaskLedger) SettleReport(taskID, reportID string) bool {
	id := strings.TrimSpace(taskID)
	if l == nil || id == "" || reportID == "" {
		return false
	}
	l.writeMu.Lock()
	l.mu.Lock()
	rec, ok := l.tasks[id]
	if l.closed || !ok || rec.PendingReportID != reportID {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return false
	}
	rec.PendingReportID = ""
	l.tasks[id] = rec
	l.invalidateParentsLocked(rec.ParentSessionID)
	subs := l.snapshotSubsLocked()
	settled := taskPersistSnapshot{rec: rec.Clone(), rev: l.dirty.rev(id)}
	l.mu.Unlock()

	l.persistUpsertsBestEffortWriteLocked("settle_report", settled)
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{rec.ParentSessionID})
	return true
}

// HoldReports 把有底的投递装入 held，不唤醒会话，等它下次开轮时一并带上；已在队列或在途的不重复装。
func (h *CollabHub) HoldReports(items []ReportItem) {
	if h == nil || len(items) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for _, item := range items {
		sid := strings.TrimSpace(item.SessionID)
		if sid == "" || !item.Durable {
			continue
		}
		cp := item
		ready := ReadyItem{Kind: ReadyOther, Report: &cp}
		s := h.slotLocked(sid)
		if h.hasReportLocked(s, ready) {
			continue
		}
		s.held = append(s.held, ready)
	}
}

// HoldsReport 报告指定投递是否还没写进会话（排队、暂存或在途）。
func (h *CollabHub) HoldsReport(sessionID, reportID string) bool {
	if h == nil || sessionID == "" || reportID == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.inflight[reportID] {
		return true
	}
	s := h.slots[sessionID]
	probe := ReadyItem{Kind: ReadyOther, Report: &ReportItem{ID: reportID, Durable: true}}
	return s != nil && h.hasReportLocked(s, probe)
}

// HasReadyFromPerson 报告就绪项里是否有用户本人点出来的答复。
func (h *CollabHub) HasReadyFromPerson(sessionID string) bool {
	if h == nil || sessionID == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.slots[sessionID]
	return s != nil && Batch{Items: s.ready}.fromPerson()
}

func (h *CollabHub) hasReportLocked(s *hubSlot, it ReadyItem) bool {
	rep := it.durableReport()
	if rep == nil {
		return false
	}
	if h.inflight[rep.ID] {
		return true
	}
	same := func(cur ReadyItem) bool {
		have := cur.durableReport()
		return have != nil && have.ID == rep.ID
	}
	return slices.ContainsFunc(s.coalesce, same) || slices.ContainsFunc(s.ready, same) || slices.ContainsFunc(s.held, same)
}

func (h *CollabHub) markInflightLocked(items []ReadyItem, on bool) {
	for _, it := range items {
		rep := it.durableReport()
		switch {
		case rep == nil:
		case on:
			h.inflight[rep.ID] = true
		default:
			delete(h.inflight, rep.ID)
		}
	}
}

// durableReport 返回有底的自有投递（任务结果、询问答复）；其他来源返回 nil。
func (it ReadyItem) durableReport() *ReportItem {
	if it.Kind == ReadyOther && it.Report != nil && it.Report.Durable && it.Report.ID != "" {
		return it.Report
	}
	return nil
}

func takeHeldReports(s *hubSlot) []ReadyItem {
	var taken, rest []ReadyItem
	for _, it := range s.held {
		if it.durableReport() != nil {
			taken = append(taken, it)
		} else {
			rest = append(rest, it)
		}
	}
	if len(taken) > 0 {
		s.held = rest
	}
	return taken
}

func settleTaskReports(tasks *TaskLedger, items []ReadyItem) {
	for _, it := range items {
		if rep := it.durableReport(); rep != nil && rep.TaskID != "" {
			tasks.SettleReport(rep.TaskID, rep.ID)
		}
	}
}

// wakeQuotaKey 返回本次领取要占用的自动唤醒额度键。
// 用户本人点出来的不算自动。空闲时自动开轮一律计次；运行中的回合收尾时，只有来信和派生汇报计次，接续自有任务结果不算新开一轮。
func wakeQuotaKey(mode ClaimMode, b Batch) (string, bool) {
	if b.fromPerson() {
		return "", false
	}
	if b.HasOther {
		return batchWakeChain(b.SessionID, nil), mode == ClaimWake
	}
	return batchWakeChain(b.SessionID, b.Items), mode == ClaimWake || mode == ClaimTurnEnd
}

// injectKey 返回用来识别「这条已经写进会话」的稳定标识；没有底的条目返回空串。
func (it ReadyItem) injectKey() string {
	if it.Kind == ReadyLetter && it.Letter != nil {
		if id := strings.TrimSpace(it.Letter.ID); id != "" {
			return "letter:" + id
		}
	}
	if rep := it.durableReport(); rep != nil {
		return "report:" + rep.ID
	}
	return ""
}

func hasInjectKeys(items []ReadyItem) bool {
	return slices.ContainsFunc(items, func(it ReadyItem) bool { return it.injectKey() != "" })
}

func recordInjectKeys(rec session.Record) []string {
	var keys []string
	if rec.Peer != nil {
		for _, l := range rec.Peer.Letters {
			if id := strings.TrimSpace(l.LetterID); id != "" {
				keys = append(keys, "letter:"+id)
			}
		}
	}
	if rec.Delivery == nil || len(rec.Delivery.Details) == 0 {
		return keys
	}
	type entry struct {
		ReportID string `json:"reportId"`
	}
	var det struct {
		Reports []entry `json:"reports"`
		Answers []entry `json:"answers"`
	}
	if json.Unmarshal(rec.Delivery.Details, &det) != nil {
		return keys
	}
	for _, r := range append(det.Reports, det.Answers...) {
		if r.ReportID != "" {
			keys = append(keys, "report:"+r.ReportID)
		}
	}
	return keys
}

// reportEntry 生成单条任务结果写入投递记录的界面条目，reportId 供重启补送时判重。
func reportEntry(r ReportItem) map[string]any {
	entry := map[string]any{
		"taskId":      cmp.Or(r.TaskID, r.ID),
		"sessionId":   r.ChildID,
		"agent":       r.Agent,
		"description": r.Title,
		"status":      r.Status,
	}
	if r.StopReason != "" {
		entry["stopReason"] = r.StopReason
	}
	if r.Durable {
		entry["reportId"] = r.ID
	}
	return entry
}
