// collab.go 实现派生会话专用汇报（report_back）、Offer 审批队列动作（offer_pending/offer_resolved）
// 以及会话记录解析辅助函数。
package subsessions

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// SubsessionActionReportBack 标识将派生会话收尾结果经 CollabHub 直接汇报给来源会话或 CallIn 子会话的受控动作。
	SubsessionActionReportBack = "report_back"
	// SubsessionActionOfferPending 标识将 spawnsession 待审 Offer 登记进宿主审批队列的受控动作。
	SubsessionActionOfferPending = "offer_pending"
	// SubsessionActionOfferResolved 标识将 spawnsession 已结案/取消/过期 Offer 移出宿主审批队列的受控动作。
	SubsessionActionOfferResolved = "offer_resolved"
)

// SubsessionReportBackRequest 描述派生会话向来源会话或 CallIn 侧聊子会话发送收尾汇报的请求载荷。
type SubsessionReportBackRequest struct {
	SessionID      string `json:"sessionId,omitempty"`
	Outcome        string `json:"outcome,omitempty"`
	Summary        string `json:"summary,omitempty"`
	PeerReadOrigin bool   `json:"peerReadOrigin,omitempty"`
	CauseBy        string `json:"causeBy,omitempty"`
	CauseSourceID  string `json:"causeSourceId,omitempty"`
	CausePluginID  string `json:"causePluginId,omitempty"`
}

// SubsessionReportBackResponse 描述派生会话汇报动作的投递结果与唤醒决策。
type SubsessionReportBackResponse struct {
	OK            bool   `json:"ok"`
	Reported      bool   `json:"reported"`
	Reason        string `json:"reason,omitempty"`
	DestSessionID string `json:"destSessionId,omitempty"`
	Wake          bool   `json:"wake,omitempty"`
	ReportID      string `json:"reportId,omitempty"`
}

// SubsessionOfferPendingRequest 描述 spawnsession 挂起 Offer 登记进宿主审批队列（AgentRuntime.Approvals）的参数。
type SubsessionOfferPendingRequest struct {
	OfferID         string `json:"offerId"`
	ToolCallID      string `json:"toolCallId,omitempty"`
	SessionID       string `json:"sessionId"`
	Title           string `json:"title,omitempty"`
	WaitingText     string `json:"waitingText,omitempty"`
	ExpiresAtUnixMs int64  `json:"expiresAtUnixMs,omitempty"`
}

// SubsessionOfferPendingResponse 描述 Offer 入队审批队列后的确认载荷。
type SubsessionOfferPendingResponse struct {
	OK      bool   `json:"ok"`
	OfferID string `json:"offerId"`
}

// SubsessionOfferResolvedRequest 描述将 Offer 从宿主审批队列移出的请求载荷。
type SubsessionOfferResolvedRequest struct {
	OfferID   string `json:"offerId"`
	SessionID string `json:"sessionId,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// SubsessionOfferResolvedResponse 描述 Offer 移出审批队列后的确认载荷。
type SubsessionOfferResolvedResponse struct {
	OK      bool   `json:"ok"`
	OfferID string `json:"offerId"`
}

// OfferPending 通知宿主将挂起的 spawnsession Offer 推入统一审批队列（AgentRuntime.Approvals）。
func (c *DefaultCollabSubsessionCoordinator) OfferPending(
	ctx context.Context,
	req SubsessionOfferPendingRequest,
) (SubsessionOfferPendingResponse, error) {
	req.OfferID = strings.TrimSpace(req.OfferID)
	req.ToolCallID = strings.TrimSpace(req.ToolCallID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.Title = strings.TrimSpace(req.Title)
	req.WaitingText = strings.TrimSpace(req.WaitingText)
	if req.OfferID == "" || req.SessionID == "" {
		return SubsessionOfferPendingResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "offerId and sessionId are required")
	}
	if !capimpl.IsSafeID(req.OfferID) || !capimpl.IsSafeID(req.SessionID) {
		return SubsessionOfferPendingResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid offerId or sessionId")
	}
	if c != nil && c.cfg.OnOfferPending != nil {
		if err := c.cfg.OnOfferPending(ctx, req); err != nil {
			return SubsessionOfferPendingResponse{}, capimpl.MapErr(ctx, err)
		}
	}
	return SubsessionOfferPendingResponse{OK: true, OfferID: req.OfferID}, nil
}

// OfferResolved 通知宿主将已作答、取消或过期的 spawnsession Offer 从统一审批队列移除。
func (c *DefaultCollabSubsessionCoordinator) OfferResolved(
	ctx context.Context,
	req SubsessionOfferResolvedRequest,
) (SubsessionOfferResolvedResponse, error) {
	req.OfferID = strings.TrimSpace(req.OfferID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.OfferID == "" {
		return SubsessionOfferResolvedResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "offerId is required")
	}
	if c != nil && c.cfg.OnOfferResolved != nil {
		if err := c.cfg.OnOfferResolved(ctx, req); err != nil {
			return SubsessionOfferResolvedResponse{}, capimpl.MapErr(ctx, err)
		}
	}
	return SubsessionOfferResolvedResponse{OK: true, OfferID: req.OfferID}, nil
}

// ReportBack 将派生会话收尾结果经 CollabHub 直接投递至来源会话或 CallIn 子会话（不消耗 PeerPacer 配额），
// 并联动 SpawnedReports 兄弟待审尾注、ToolCallID 截断校验与来源来信已回复结算。
func (c *DefaultCollabSubsessionCoordinator) ReportBack(
	ctx context.Context,
	req SubsessionReportBackRequest,
) (SubsessionReportBackResponse, error) {
	if c == nil {
		return SubsessionReportBackResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession coordinator unavailable")
	}
	return DispatchSpawnedReportBack(ctx, ReportBackDeps{
		Store:          c.cfg.Store,
		Hub:            c.cfg.CollabHub,
		SpawnedReports: c.cfg.SpawnedReports,
		CauseTracker:   c.cfg.CauseTracker,
		LetterLedger:   c.cfg.LetterLedger,
		Now:            c.now,
	}, req)
}

// ReportBackDeps 汇集派生会话收尾汇报所需的只读存储、协作投递总线、兄弟跟踪器与来信账本。
type ReportBackDeps struct {
	Store          *session.Store
	Hub            *delivery.CollabHub
	SpawnedReports *delivery.SpawnedReportTracker
	CauseTracker   *delivery.CauseTracker
	LetterLedger   *delivery.LetterLedger
	Now            func() time.Time
}

// DispatchSpawnedReportBack 执行派生会话收尾结果向来源会话或 CallIn 侧聊子会话的受控投递与来信结算。
func DispatchSpawnedReportBack(
	ctx context.Context,
	d ReportBackDeps,
	req SubsessionReportBackRequest,
) (SubsessionReportBackResponse, error) {
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" || !capimpl.IsSafeID(sid) {
		return SubsessionReportBackResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "valid sessionId is required")
	}
	if d.Store == nil {
		return SubsessionReportBackResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	sum, err := d.Store.Get(ctx, sid)
	if err != nil {
		return SubsessionReportBackResponse{}, capimpl.MapErr(ctx, err)
	}
	if sum.IsChild() || sum.SpawnedFromMeta == nil || !sum.SpawnedFromMeta.ReportBack {
		return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "not_report_back"}, nil
	}
	originID := strings.TrimSpace(sum.SpawnedFromMeta.SessionID)
	if originID == "" {
		return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "missing_origin"}, nil
	}
	destID := cmp.Or(strings.TrimSpace(sum.SpawnedFromMeta.CallIn), originID)

	var sibStatus delivery.SiblingWaitStatus
	if d.SpawnedReports != nil {
		sibStatus = d.SpawnedReports.MarkSiblingFinished(sid)
	}

	stopReason := normalizeSpawnedStopReason(req.Outcome)
	if stopReason == "cancelled" {
		return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "cancelled", DestSessionID: destID}, nil
	}
	destSum, dErr := d.Store.Get(ctx, destID)
	if dErr != nil {
		return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "destination_missing", DestSessionID: destID}, nil
	}
	if destSum.Archived {
		return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "destination_archived", DestSessionID: destID}, nil
	}
	if cid := strings.TrimSpace(sum.SpawnedFromMeta.ToolCallID); cid != "" {
		if !sessionHasToolCall(ctx, d.Store, destID, cid) {
			return SubsessionReportBackResponse{OK: true, Reported: false, Reason: "origin_tool_call_truncated", DestSessionID: destID}, nil
		}
	}
	recs, rErr := d.Store.Records(ctx, sid)
	if rErr != nil {
		return SubsessionReportBackResponse{}, capimpl.MapErr(ctx, rErr)
	}
	if d.Hub == nil {
		return SubsessionReportBackResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "collaboration delivery hub unavailable")
	}

	body := extractLastAssistantReplyFromRecords(recs)
	if body == "" {
		body = strings.TrimSpace(req.Summary)
	}
	status := "done"
	incomplete := false
	if stopReason != "done" {
		status = "failed"
		incomplete = true
	}

	var cause delivery.TurnCause
	if by := strings.TrimSpace(req.CauseBy); by != "" {
		cause = delivery.TurnCause{
			By:       delivery.TurnCauseKind(by),
			SourceID: strings.TrimSpace(req.CauseSourceID),
			PluginID: strings.TrimSpace(req.CausePluginID),
		}
	}
	if cause.IsZero() && d.CauseTracker != nil {
		if cur, ok := d.CauseTracker.Current(sid); ok {
			cause = cur
		}
	}
	if cause.IsZero() && countAssistantMessagesInRecords(recs) <= 1 {
		cause = delivery.TurnCause{By: delivery.CauseLaunch, SourceID: originID, PluginID: "plume.spawn-session"}
	}

	waitingLabels := make([]string, 0, len(sibStatus.WaitingApproval))
	for _, sib := range sibStatus.WaitingApproval {
		lbl := cmp.Or(strings.TrimSpace(sib.Label), sib.SessionID)
		if sib.SessionID != "" && !strings.Contains(lbl, sib.SessionID) {
			lbl = fmt.Sprintf("%s（%s）", lbl, sib.SessionID)
		}
		waitingLabels = append(waitingLabels, lbl)
	}

	nowFn := d.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	reportID := fmt.Sprintf("rep-%s-%d", sid, now.UnixNano())
	wake := delivery.ShouldWakeOrigin(cause, req.PeerReadOrigin, stopReason)
	d.Hub.EnqueueSpawnedReport(delivery.SpawnedReportItem{
		ID:            reportID,
		OriginID:      destID,
		SpawnedID:     sid,
		Name:          strings.TrimSpace(sum.SpawnedFromMeta.Name),
		Title:         cmp.Or(strings.TrimSpace(sum.Title), SessionLabel(sum)),
		Status:        status,
		Incomplete:    incomplete,
		Body:          delivery.ExcerptRunes(body, delivery.ReportMaxChars),
		Wake:          wake,
		ApprovalTail:  sibStatus.ApprovalTail,
		WaitingLabels: waitingLabels,
		QueuedAt:      now,
	})
	if stopReason == "done" && d.LetterLedger != nil {
		MarkLettersReplied(d.LetterLedger, sid, destID, reportID)
	}
	return SubsessionReportBackResponse{
		OK:            true,
		Reported:      true,
		DestSessionID: destID,
		Wake:          wake,
		ReportID:      reportID,
	}, nil
}

func messageHasToolUseID(m llm.Message, callID string) bool {
	for _, p := range m.Content {
		if p.Type == "tool_use" && p.ID == callID {
			return true
		}
	}
	return false
}

func hasUnmatchedToolUse(recs []session.Record) bool {
	if len(recs) == 0 {
		return false
	}
	last := recs[len(recs)-1].Message
	if last.Role != llm.RoleAssistant {
		return false
	}
	for _, p := range last.Content {
		if p.Type == "tool_use" {
			return true
		}
	}
	return false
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

func extractLastAssistantReplyFromRecords(recs []session.Record) string {
	for i := len(recs) - 1; i >= 0; i-- {
		if recs[i].Message.Role == llm.RoleAssistant {
			if txt := strings.TrimSpace(recs[i].Message.Text()); txt != "" {
				return txt
			}
		}
	}
	return ""
}

func countAssistantMessagesInRecords(recs []session.Record) int {
	n := 0
	for _, r := range recs {
		if r.Message.Role == llm.RoleAssistant && strings.TrimSpace(r.Message.Text()) != "" {
			n++
		}
	}
	return n
}

func normalizeSpawnedStopReason(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "", "completed", "done":
		return "done"
	case "cancelled", "canceled", "aborted", "interrupted", "stopped":
		return "cancelled"
	default:
		return strings.ToLower(strings.TrimSpace(outcome))
	}
}
