// steward_ops.go 实现 Steward 独占代管能力（session.manage）的强制来源标注与永禁 always_allow 安全门禁。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type stewardHandler struct {
	ops StewardOps
}

func registerStewardHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	h := &stewardHandler{ops: deps.StewardOps}
	r.RegisterExtra(pluginapi.CapSessionManage, h.handleManage)
}

func (h *stewardHandler) handleManage(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	// 双重安全门禁：即使绕过上层 capgate 直调 Router，也强制复核 manage=sessions 与实时 StewardActive。
	if req.Caller.Manage != pluginapi.StewardManageSessions || !req.Caller.StewardActive {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "session.manage requires active steward with manage=sessions scope")
	}
	pluginID := strings.TrimSpace(req.Caller.PluginID)
	if !IsSafeID(pluginID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "session.manage requires valid caller pluginId")
	}
	if h.ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "steward operations are not configured")
	}

	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "post":
		return h.handlePost(ctx, pluginID, req)
	case "respond":
		return h.handleRespond(ctx, pluginID, req)
	case "answer":
		return h.handleAnswer(ctx, pluginID, req)
	case "stop":
		return h.handleStop(ctx, pluginID, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown session.manage action %q", req.Action))
	}
}

func (h *stewardHandler) handlePost(ctx context.Context, pluginID string, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
		Text      string  `json:"text"`
		// SourceNotice 刻意解析但永不采信，防止插件隐藏或篡改宿主强制标注的未核实转话来源。
		SourceNotice string `json:"sourceNotice,omitempty"`
	}
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	text, err := validateText(in.Text, "steward post")
	if err != nil {
		return nil, err
	}
	sourceNotice := stewardRelayNotice(pluginID)
	res, err := h.ops.PostMessage(ctx, pluginID, sid, text, sourceNotice)
	if err != nil {
		return nil, MapErr(ctx, err)
	}
	return MarshalJSON(map[string]any{
		"ok":           true,
		"sessionId":    sid,
		"sourceNotice": sourceNotice,
		"result":       res,
	})
}

func (h *stewardHandler) handleRespond(ctx context.Context, pluginID string, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		SessionID  *string `json:"sessionId,omitempty"`
		ApprovalID string  `json:"approvalId"`
		Decision   string  `json:"decision"`
	}
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	approvalID := strings.TrimSpace(in.ApprovalID)
	if !IsSafeID(approvalID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "approvalId is required")
	}
	decision, err := stewardNormalizeDecision(in.Decision)
	if err != nil {
		return nil, err
	}
	if err := h.ops.RespondApproval(ctx, pluginID, sid, approvalID, decision); err != nil {
		return nil, MapErr(ctx, err)
	}
	return MarshalJSON(map[string]any{
		"ok":         true,
		"sessionId":  sid,
		"approvalId": approvalID,
		"decision":   decision,
	})
}

func (h *stewardHandler) handleAnswer(ctx context.Context, pluginID string, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		SessionID *string         `json:"sessionId,omitempty"`
		RequestID string          `json:"requestId"`
		Answer    json.RawMessage `json:"answer"`
	}
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	requestID := strings.TrimSpace(in.RequestID)
	if !IsSafeID(requestID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "requestId is required")
	}
	answer := bytes.TrimSpace(in.Answer)
	if len(answer) == 0 || !json.Valid(answer) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "answer must be valid JSON")
	}
	cp := make(json.RawMessage, len(answer))
	copy(cp, answer)
	if err := h.ops.AnswerHuman(ctx, pluginID, sid, requestID, cp); err != nil {
		return nil, MapErr(ctx, err)
	}
	return MarshalJSON(map[string]any{
		"ok":        true,
		"sessionId": sid,
		"requestId": requestID,
	})
}

func (h *stewardHandler) handleStop(ctx context.Context, pluginID string, req capgate.Request) (json.RawMessage, error) {
	sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := h.ops.StopSession(ctx, pluginID, sid); err != nil {
		return nil, MapErr(ctx, err)
	}
	return MarshalJSON(map[string]any{"ok": true, "sessionId": sid})
}

func stewardRelayNotice(pluginID string) string {
	return "由「" + pluginID + "」代管转话（来源未经本机用户核实）"
}

func stewardNormalizeDecision(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "decision is required")
	case "once", "allow_once":
		return "once", nil
	case "reject", "deny":
		return "reject", nil
	default:
		// 硬拦截 always_allow / always 及任何非 once/reject 决策，杜绝 Steward 授予「以后不再问」。
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "steward cannot grant always_allow")
	}
}
