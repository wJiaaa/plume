// collab.go 实现 Offer 审批队列受控动作（offer_pending/offer_resolved）以及会话记录 tool_use 截断辅助函数。
package subsessions

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// SubsessionActionOfferPending 标识将 spawnsession 待审 Offer 登记进宿主审批队列的受控动作。
	SubsessionActionOfferPending = "offer_pending"
	// SubsessionActionOfferResolved 标识将 spawnsession 已结案/取消/过期 Offer 移出宿主审批队列的受控动作。
	SubsessionActionOfferResolved = "offer_resolved"
)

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
