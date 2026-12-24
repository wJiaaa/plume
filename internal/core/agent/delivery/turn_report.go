// turn_report.go 实现宿主轮末派生回传直判（Coordinator.FinishTurn），原子摘除因果快照并统筹
// 未归子任务 CarryWake 暂缓、同源兄弟聚批等待/释放、来源会话唤醒投递与已读来信精准结算。
// 核心入口：FinishedTurn、TurnReportResult、(*Coordinator).FinishTurn。
package delivery

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// FinishedTurn 描述宿主轮末收尾时交给 Coordinator.FinishTurn 的不可变单轮结算载荷。
type FinishedTurn struct {
	SessionID string
	TurnID    string
	Outcome   string
	ReplyText string
	Store     *session.Store
}

// TurnReportResult 描述宿主轮末派生回传裁决的结果，供宿主收尾日志与单测核验。
type TurnReportResult struct {
	Snapshot      TurnSnapshot
	HadSnapshot   bool
	Reported      bool
	Deferred      bool
	CarriedWake   bool
	Wake          bool
	DestSessionID string
	ReportID      string
	Reason        string
}

// FinishTurn 在宿主轮末收尾同步点原子摘除 (SessionID, TurnID) 对应的因果快照，并直判派生回传：
//   - 若无匹配活跃轮次（如已被先前的正常收尾消费，或滞后旧轮晚于新轮结束），立即幂等返回不重复回传；
//   - 若为 ReportBack 派生会话且仍有未归托管子任务（PendingSummary > 0），记录 CarryWake 暂缓回传至收尾轮；
//   - 否则结合实时 ApprovalProbe 判定兄弟聚批（Defer 等待 / Release 合并释放），并通过 CollabHub 投递给来源或 CallIn 会话；
//   - 成功投递且本轮正常完成时，仅对本轮实际读过且处于 LetterRead 状态的来源来信精准结清为 LetterReplied。
func (c *Coordinator) FinishTurn(ctx context.Context, turn FinishedTurn) TurnReportResult {
	sid := strings.TrimSpace(turn.SessionID)
	tid := strings.TrimSpace(turn.TurnID)
	if c == nil || sid == "" {
		return TurnReportResult{Reason: "invalid_session"}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	snap, hadSnap := c.causes.Finish(sid, tid)
	res := TurnReportResult{
		Snapshot:    snap,
		HadSnapshot: hadSnap,
	}
	if !hadSnap {
		res.Reason = "no_active_turn"
		return res
	}
	if c.closed.Load() {
		res.Reason = "closed"
		return res
	}

	store := turn.Store
	if store == nil {
		store = c.store.Load()
	}
	if store == nil {
		res.Reason = "no_store"
		return res
	}

	sum, err := store.Get(ctx, sid)
	if err != nil {
		res.Reason = "session_missing"
		return res
	}
	if sum.IsChild() || sum.SpawnedFromMeta == nil || !sum.SpawnedFromMeta.ReportBack {
		res.Reason = "not_report_back"
		return res
	}
	originID := strings.TrimSpace(sum.SpawnedFromMeta.SessionID)
	if originID == "" {
		res.Reason = "missing_origin"
		return res
	}
	destID := cmp.Or(strings.TrimSpace(sum.SpawnedFromMeta.CallIn), originID)
	res.DestSessionID = destID

	stopReason := normalizeReportStopReason(turn.Outcome)
	if stopReason == "cancelled" {
		if c.spawnedReports != nil {
			c.spawnedReports.TakeCarry(sid)
			c.spawnedReports.takeCarryReadLetters(sid)
			sibStatus := c.spawnedReports.MarkSiblingFinished(ctx, sid)
			groupID := cmp.Or(sibStatus.OriginID, originID)
			if !sibStatus.ShouldWait {
				c.spawnedReports.Release(groupID, nil, waitingLabelsFromStatus(sibStatus))
			}
		}
		res.Reason = "cancelled"
		return res
	}

	peerReadOrigin := snap.HasReadFrom(originID) || (destID != originID && snap.HasReadFrom(destID))
	readFromDest := collectReadLetterIDsForTargets(snap, originID, destID)

	// 本轮结束仍有托管子任务在排队/运行中：不发半截报告，顺延唤醒权与已读来信至收尾轮。
	if pendingCount, _ := c.PendingSummary(sid); pendingCount > 0 {
		if c.spawnedReports != nil {
			if ShouldWakeOrigin(snap.Cause, peerReadOrigin, stopReason) {
				c.spawnedReports.CarryWake(sid)
				res.CarriedWake = true
			}
			if len(readFromDest) > 0 {
				c.spawnedReports.carryReadLetters(sid, readFromDest)
			}
		}
		res.Reason = "awaiting_children"
		return res
	}

	carriedWake := false
	if c.spawnedReports != nil {
		carriedWake = c.spawnedReports.TakeCarry(sid)
		for _, id := range c.spawnedReports.takeCarryReadLetters(sid) {
			if id != "" && !slices.Contains(readFromDest, id) {
				readFromDest = append(readFromDest, id)
			}
		}
	}

	var sibStatus SiblingWaitStatus
	if c.spawnedReports != nil {
		sibStatus = c.spawnedReports.MarkSiblingFinished(ctx, sid)
	}
	groupID := cmp.Or(sibStatus.OriginID, originID)
	waitingLabels := waitingLabelsFromStatus(sibStatus)
	releasePendingSiblings := func() {
		if c.spawnedReports != nil && !sibStatus.ShouldWait {
			c.spawnedReports.Release(groupID, nil, waitingLabels)
		}
	}

	destSum, dErr := store.Get(ctx, destID)
	if dErr != nil {
		releasePendingSiblings()
		res.Reason = "destination_missing"
		return res
	}
	if destSum.Archived {
		releasePendingSiblings()
		res.Reason = "destination_archived"
		return res
	}
	if cid := strings.TrimSpace(sum.SpawnedFromMeta.ToolCallID); cid != "" {
		if !sessionHasToolCall(ctx, store, destID, cid) {
			releasePendingSiblings()
			res.Reason = "origin_tool_call_truncated"
			return res
		}
	}
	if c.hub == nil {
		res.Reason = "hub_unavailable"
		return res
	}

	status := "done"
	incomplete := false
	if stopReason != "done" {
		status = "failed"
		incomplete = true
	}

	now := c.now()
	reportID := fmt.Sprintf("rep-%s-%d", sid, now.UnixNano())
	wake := ShouldWakeOrigin(snap.Cause, peerReadOrigin, stopReason) || (stopReason == "done" && carriedWake)
	item := SpawnedReportItem{
		ID:            reportID,
		OriginID:      destID,
		SpawnedID:     sid,
		Name:          strings.TrimSpace(sum.SpawnedFromMeta.Name),
		Title:         cmp.Or(strings.TrimSpace(sum.Title), strings.TrimSpace(sum.SpawnedFromMeta.Name), sid),
		Status:        status,
		Incomplete:    incomplete,
		Body:          ExcerptRunes(turn.ReplyText, ReportMaxChars),
		Wake:          wake,
		Chain:         strings.TrimSpace(snap.Cause.Chain),
		WaitingLabels: waitingLabels,
		QueuedAt:      now,
	}

	if c.spawnedReports != nil && sibStatus.ShouldWait {
		c.spawnedReports.Defer(groupID, item)
		res.Deferred = true
	} else if c.spawnedReports != nil {
		c.spawnedReports.Release(groupID, &item, waitingLabels)
	} else {
		c.hub.EnqueueSpawnedReport(item)
	}

	if stopReason == "done" && c.ledger != nil && len(readFromDest) > 0 {
		settleReportRepliedLetters(c.ledger, sid, originID, destID, readFromDest, reportID)
	}

	res.Reported = true
	res.Wake = wake
	res.ReportID = reportID
	return res
}

func collectReadLetterIDsForTargets(snap TurnSnapshot, originID, destID string) []string {
	ids := snap.ReadLetterIDsFrom(originID)
	if destID != originID {
		for _, id := range snap.ReadLetterIDsFrom(destID) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func settleReportRepliedLetters(ledger *LetterLedger, sid, originID, destID string, letterIDs []string, reportID string) {
	for _, lid := range letterIDs {
		rec, ok := ledger.Get(lid)
		if !ok || rec.Fate != LetterRead {
			continue
		}
		if strings.TrimSpace(rec.Letter.ToSessionID) != sid {
			continue
		}
		from := strings.TrimSpace(rec.Letter.FromSessionID)
		if from != originID && from != destID {
			continue
		}
		ledger.MarkReplied(lid, reportID)
	}
}

func sessionHasToolCall(ctx context.Context, store *session.Store, sessionID, toolCallID string) bool {
	recs, err := store.Records(ctx, sessionID)
	if err != nil {
		return false
	}
	for _, r := range recs {
		if messageHasToolUseID(r.Message, toolCallID) {
			return true
		}
	}
	return false
}

func messageHasToolUseID(m llm.Message, callID string) bool {
	for _, part := range m.Content {
		if part.Type == "tool_use" && part.ID == callID {
			return true
		}
	}
	return false
}

func normalizeReportStopReason(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "", "completed", "done":
		return "done"
	case "cancelled", "canceled", "aborted", "interrupted", "stopped":
		return "cancelled"
	default:
		return strings.ToLower(strings.TrimSpace(outcome))
	}
}
