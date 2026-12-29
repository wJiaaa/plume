// steward_ops.go 实现 Steward 独占代管能力（session.manage）、只读脱敏上下文查询（engine.list / projects.list /
// models.list / permissions.read）与统一审计日志包装。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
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
	registerAudited(r, deps, pluginapi.CapEngineList, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleEngineList(ctx, deps, req)
	})
}

func registerContextQueryHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	registerAudited(r, deps, pluginapi.CapProjectsList, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleProjectsList(ctx, deps, req)
	})
	registerAudited(r, deps, pluginapi.CapModelsList, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleModelsList(ctx, deps, req)
	})
	registerAudited(r, deps, pluginapi.CapPermissionsRead, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handlePermissionsRead(ctx, deps, req)
	})
}

func auditConfigFromDeps(deps Deps) capimpl.AuditConfig {
	cfg := capimpl.AuditConfig{Log: deps.AuditLog}
	if deps.Store != nil {
		cfg.RootSessionID = deps.Store.RootSessionID
	}
	return cfg
}

func registerAudited(r *capimpl.Router, deps Deps, cap pluginapi.Capability, h capgate.Handler) {
	capimpl.RegisterAudited(r, auditConfigFromDeps(deps), cap, h)
}

func handleEngineList(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	pluginID := strings.TrimSpace(req.Caller.PluginID)
	if !capimpl.IsSafeID(pluginID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "engine.list requires valid caller pluginId")
	}
	if !hasCapGrant(req.Caller.Capabilities, pluginapi.CapEngineList) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, `capability "engine.list" is not granted`)
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "list" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown engine.list action %q", req.Action))
	}
	var in struct {
		IncludeModels *bool  `json:"includeModels,omitempty"`
		AgentID       string `json:"agentId,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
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
					Name:             capimpl.SanitizeEngineText(m.Model.Name),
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
			DisplayName:  capimpl.SanitizeEngineText(a.DisplayName),
			Description:  capimpl.SanitizeEngineText(a.Description),
			Icon:         capimpl.SanitizeEngineText(a.Icon),
			ModelMode:    a.ModelMode,
			Capabilities: a.Capabilities,
			NativeTools:  slices.Clone(a.NativeTools),
			Status:       string(a.Status),
			ModelCount:   modelCount,
			Models:       summaries,
			ErrorSummary: capimpl.SanitizeEngineText(a.LastError),
		})
	}
	return capimpl.MarshalJSON(map[string]any{"agents": items, "total": len(items)})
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
	if !capimpl.IsSafeID(pluginID) {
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
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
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
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{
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
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	approvalID := strings.TrimSpace(in.ApprovalID)
	if !capimpl.IsSafeID(approvalID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "approvalId is required")
	}
	decision, err := stewardNormalizeDecision(in.Decision)
	if err != nil {
		return nil, err
	}
	if err := h.ops.RespondApproval(ctx, pluginID, sid, approvalID, decision); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{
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
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	requestID := strings.TrimSpace(in.RequestID)
	if !capimpl.IsSafeID(requestID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "requestId is required")
	}
	answer := bytes.TrimSpace(in.Answer)
	if len(answer) == 0 || !json.Valid(answer) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "answer must be valid JSON")
	}
	cp := make(json.RawMessage, len(answer))
	copy(cp, answer)
	if err := h.ops.AnswerHuman(ctx, pluginID, sid, requestID, cp); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{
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
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid})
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

func requireReadonlyContextGrant(ctx context.Context, req capgate.Request, cap pluginapi.Capability) error {
	if err := capgate.ContextError(ctx); err != nil {
		return err
	}
	if !capimpl.IsSafeID(strings.TrimSpace(req.Caller.PluginID)) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("%s requires valid caller pluginId", cap))
	}
	if !hasCapGrant(req.Caller.Capabilities, cap) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("capability %q is not granted", cap))
	}
	var unused struct{}
	return capimpl.DecodePayload(req.Payload, &unused)
}

func handleProjectsList(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "list" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown projects.list action %q", req.Action))
	}
	if err := requireReadonlyContextGrant(ctx, req, pluginapi.CapProjectsList); err != nil {
		return nil, err
	}
	if deps.SessionOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "project listing is not configured")
	}
	raw, err := deps.SessionOps.ListProjects(ctx)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	items, err := projectSafeProjects(raw)
	if err != nil {
		return nil, err
	}
	return capimpl.MarshalJSON(pluginapi.ProjectsListResponse{
		Projects: items,
		Total:    len(items),
	})
}

func projectSafeProjects(raw any) ([]pluginapi.ProjectInfo, error) {
	if raw == nil {
		return []pluginapi.ProjectInfo{}, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode project catalog")
	}
	var wire []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Path      string `json:"path"`
		IsDefault bool   `json:"isDefault"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected project catalog payload")
	}
	items := make([]pluginapi.ProjectInfo, 0, len(wire))
	for _, p := range wire {
		id := strings.TrimSpace(p.ID)
		name := strings.TrimSpace(p.Name)
		if id == "" && name == "" {
			continue
		}
		items = append(items, pluginapi.ProjectInfo{
			ID:        id,
			Name:      name,
			Path:      strings.TrimSpace(p.Path),
			IsDefault: p.IsDefault,
		})
	}
	return items, nil
}

func handleModelsList(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "list" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown models.list action %q", req.Action))
	}
	if err := requireReadonlyContextGrant(ctx, req, pluginapi.CapModelsList); err != nil {
		return nil, err
	}
	if deps.SessionOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "model listing is not configured")
	}
	raw, err := deps.SessionOps.ListModels(ctx)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	projected, err := projectSafeModels(raw)
	if err != nil {
		return nil, err
	}
	// 严禁把纯生图模型混入对话 Models 列表，防止污染外部对话插件下拉框。
	items := make([]pluginapi.ModelInfo, 0, len(projected))
	for _, m := range projected {
		if m.ImageOutput {
			continue
		}
		items = append(items, m)
	}
	defaultModel := ""
	if deps.DefaultModelOps != nil {
		if dm, dmErr := deps.DefaultModelOps.GetDefaultModel(ctx); dmErr == nil {
			defaultModel = strings.TrimSpace(dm)
		}
	}
	var (
		imageItems        []pluginapi.ModelInfo
		defaultImageModel string
	)
	imgOps := deps.ImageModelCatalogOps
	if imgOps == nil {
		if fallback, ok := deps.SessionOps.(ImageModelCatalogOps); ok {
			imgOps = fallback
		}
	}
	if imgOps != nil {
		rawImg, imgErr := imgOps.ListImageModels(ctx)
		if imgErr != nil {
			return nil, capimpl.MapErr(ctx, imgErr)
		}
		projectedImg, projErr := projectSafeModels(rawImg)
		if projErr != nil {
			return nil, projErr
		}
		if len(projectedImg) > 0 {
			imageItems = make([]pluginapi.ModelInfo, len(projectedImg))
			for i, m := range projectedImg {
				m.ImageOutput = true
				imageItems[i] = m
			}
		}
		if dim, dimErr := imgOps.DefaultImageModel(ctx); dimErr == nil {
			defaultImageModel = strings.TrimSpace(dim)
		}
		if defaultImageModel == "" && len(imageItems) > 0 {
			defaultImageModel = imageItems[0].ID
		}
	}
	return capimpl.MarshalJSON(pluginapi.ModelsListResponse{
		Models:            items,
		DefaultModel:      defaultModel,
		ImageModels:       imageItems,
		DefaultImageModel: defaultImageModel,
		Total:             len(items),
	})
}

func projectSafeModels(raw any) ([]pluginapi.ModelInfo, error) {
	if raw == nil {
		return []pluginapi.ModelInfo{}, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode model catalog")
	}
	// 严格按白名单字段投影脱敏，绝不透传底层可能携带的 API Key、Token、Header 或 BaseURL。
	var wire []struct {
		ID               string `json:"id"`
		ProviderID       string `json:"providerId"`
		ModelID          string `json:"modelId"`
		Name             string `json:"name"`
		Provider         string `json:"provider"`
		ContextTokens    int    `json:"contextTokens"`
		SupportsThinking bool   `json:"supportsThinking"`
		SupportsImages   bool   `json:"supportsImages"`
		SupportsTools    bool   `json:"supportsTools"`
		ImageOutput      bool   `json:"imageOutput"`
		ExternalEngine   bool   `json:"externalEngine"`
		IsExternalEngine bool   `json:"isExternalEngine"`
		HarnessID        string `json:"harnessId"`
		AgentID          string `json:"agentId"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected model catalog payload")
	}
	items := make([]pluginapi.ModelInfo, 0, len(wire))
	for _, m := range wire {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		harnessID := pickFirst(m.HarnessID, m.AgentID)
		items = append(items, pluginapi.ModelInfo{
			ID:               id,
			ProviderID:       strings.TrimSpace(m.ProviderID),
			ModelID:          strings.TrimSpace(m.ModelID),
			Name:             capimpl.SanitizeEngineText(pickFirst(m.Name, m.ModelID)),
			Provider:         capimpl.SanitizeEngineText(m.Provider),
			ContextTokens:    m.ContextTokens,
			SupportsThinking: m.SupportsThinking,
			SupportsImages:   m.SupportsImages,
			SupportsTools:    m.SupportsTools,
			ImageOutput:      m.ImageOutput,
			ExternalEngine:   m.ExternalEngine || m.IsExternalEngine,
			HarnessID:        harnessID,
		})
	}
	return items, nil
}

func handlePermissionsRead(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "get" && a != "global" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown permissions.read action %q", req.Action))
	}
	if err := requireReadonlyContextGrant(ctx, req, pluginapi.CapPermissionsRead); err != nil {
		return nil, err
	}
	if deps.GlobalPermission == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "global permission query is not configured")
	}
	rawMode, err := deps.GlobalPermission(ctx)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	mode, ok := normalizeGlobalPermissionMode(rawMode)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected global permission mode")
	}
	return capimpl.MarshalJSON(pluginapi.PermissionProfile{Mode: mode})
}

func normalizeGlobalPermissionMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "ask":
		return "ask", true
	case "auto", "full":
		return "auto", true
	case "bypass":
		return "bypass", true
	default:
		return "", false
	}
}
