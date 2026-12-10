// steward_ops.go 实现 Steward 独占代管能力（session.manage）、只读脱敏 engine.list 能力与统一审计日志包装。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	registerAudited(r, deps, pluginapi.CapSessionManage, h.handleManage)
}

func registerEngineListHandler(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	registerAudited(r, deps, CapEngineList, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleEngineList(ctx, deps, req)
	})
}

func registerAudited(r *capimpl.Router, deps Deps, cap pluginapi.Capability, h capgate.Handler) {
	if r == nil {
		return
	}
	if deps.AuditLog == nil {
		r.RegisterExtra(cap, h)
		return
	}
	r.RegisterExtra(cap, wrapAudit(r, deps, cap, h))
}

func wrapAudit(r *capimpl.Router, deps Deps, cap pluginapi.Capability, h capgate.Handler) capgate.Handler {
	return func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		res, err := h(ctx, req)
		turnID := strings.TrimSpace(req.CallID)
		sessionID := strings.TrimSpace(req.SessionID)
		if tc, ok := r.LookupCall(req.CallID); ok && tc != nil {
			if strings.TrimSpace(tc.TurnID) != "" {
				turnID = strings.TrimSpace(tc.TurnID)
			}
			if strings.TrimSpace(tc.SessionID) != "" {
				sessionID = strings.TrimSpace(tc.SessionID)
			}
		}
		rootSessionID := sessionID
		if sessionID != "" && deps.Store != nil {
			if resolved, rerr := deps.Store.RootSessionID(ctx, sessionID); rerr == nil && strings.TrimSpace(resolved) != "" {
				rootSessionID = strings.TrimSpace(resolved)
			}
		}
		entry := AuditEntry{
			PluginID:      sanitizeAuditField(req.Caller.PluginID),
			Capability:    string(cap),
			Action:        sanitizeAuditField(req.Action),
			TurnID:        sanitizeAuditField(turnID),
			SessionID:     sanitizeAuditField(sessionID),
			RootSessionID: sanitizeAuditField(rootSessionID),
			OK:            err == nil,
		}
		if err != nil {
			var perr *pluginapi.Error
			if errors.As(err, &perr) && perr != nil {
				entry.ErrorCode = string(perr.Code)
				entry.ErrorSummary = sanitizeEngineText(perr.Message)
			} else {
				entry.ErrorSummary = sanitizeEngineText(err.Error())
			}
		}
		deps.AuditLog(entry)
		return res, err
	}
}

func handleEngineList(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	pluginID := strings.TrimSpace(req.Caller.PluginID)
	if !IsSafeID(pluginID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "engine.list requires valid caller pluginId")
	}
	if !hasCapGrant(req.Caller.Capabilities, CapEngineList) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, `capability "engine.list" is not granted`)
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "list" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown engine.list action %q", req.Action))
	}
	var in struct {
		IncludeModels *bool  `json:"includeModels,omitempty"`
		AgentID       string `json:"agentId,omitempty"`
	}
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	filterAgentID := strings.TrimSpace(in.AgentID)
	if len(filterAgentID) > 128 || strings.ContainsRune(filterAgentID, 0) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid engine.list agentId")
	}
	if deps.Agents == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "engine registry is not configured")
	}
	includeModels := in.IncludeModels == nil || *in.IncludeModels
	agents := deps.Agents.ListAgents()
	items := make([]EngineListItem, 0, len(agents))
	for _, a := range agents {
		if filterAgentID != "" && a.ID != filterAgentID {
			continue
		}
		cachedModels := deps.Agents.CachedModelsForAgent(a.ID)
		modelCount := max(a.ModelCount, len(cachedModels))
		var summaries []EngineModelSummary
		if includeModels && len(cachedModels) > 0 {
			summaries = make([]EngineModelSummary, 0, len(cachedModels))
			for _, m := range cachedModels {
				summaries = append(summaries, EngineModelSummary{
					ModelID:          strings.TrimSpace(m.Model.ModelID),
					Name:             sanitizeEngineText(m.Model.Name),
					ContextWindow:    m.Model.ContextWindow,
					MaxOutputTokens:  m.Model.MaxOutputTokens,
					SupportsThinking: m.Model.SupportsThinking,
					SupportsImages:   m.Model.SupportsImages,
					SupportsTools:    m.Model.SupportsTools,
				})
			}
		}
		items = append(items, EngineListItem{
			ID:           a.ID,
			PluginID:     a.PluginID,
			EngineID:     a.EngineID,
			Builtin:      a.Builtin,
			DisplayName:  sanitizeEngineText(a.DisplayName),
			Description:  sanitizeEngineText(a.Description),
			Icon:         sanitizeEngineText(a.Icon),
			ModelMode:    a.ModelMode,
			Capabilities: a.Capabilities,
			NativeTools:  slices.Clone(a.NativeTools),
			Status:       string(a.Status),
			ModelCount:   modelCount,
			Models:       summaries,
			ErrorSummary: sanitizeEngineText(a.LastError),
		})
	}
	return MarshalJSON(map[string]any{"agents": items, "total": len(items)})
}

func hasCapGrant(grants []pluginapi.CapabilityGrant, want pluginapi.Capability) bool {
	for _, g := range grants {
		if g.Name == want {
			return true
		}
	}
	return false
}

func (h *stewardHandler) handleManage(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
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
