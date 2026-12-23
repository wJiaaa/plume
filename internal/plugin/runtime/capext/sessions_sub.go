// sessions_sub.go 实现子会话生命周期能力网关（sessions.subsession：launch/start/wait/report/task/tools/report_back/offer）
// 与会话压缩、插话、发信/写草稿及停止能力；Launch 与 Start 统一收敛至 subsessions.NormalizeLaunchPolicy 策略源。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	sessDefaultWaitTimeout = subsessions.DefaultWaitTimeout
	sessMaxWaitTimeout     = subsessions.MaxWaitTimeout
	sessMaxWaitTimeoutMs   = subsessions.MaxWaitTimeoutMs
)

type sessRefPayload struct {
	SessionID    *string `json:"sessionId,omitempty"`
	JobID        string  `json:"jobId,omitempty"`
	WakeupID     string  `json:"wakeupId,omitempty"`
	Instructions string  `json:"instructions,omitempty"`
}

func (h *sessionHandler) resolveCollabSubsessionOps() subsessions.CollabSubsessionOps {
	if h.deps.CollabSubsessionOps != nil {
		return h.deps.CollabSubsessionOps
	}
	if h.deps.TaskLedger == nil && h.deps.ListTools == nil {
		return nil
	}
	var listFn func(context.Context, string) ([]pluginapi.SubsessionToolInfo, error)
	if h.deps.ListTools != nil {
		rawList := h.deps.ListTools
		listFn = func(ctx context.Context, sid string) ([]pluginapi.SubsessionToolInfo, error) {
			metas, err := rawList(ctx, sid)
			if err != nil {
				return nil, err
			}
			return ToolMetasToSubsessionTools(metas), nil
		}
	}
	return subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store:          h.deps.Store,
		TaskLedger:     h.deps.TaskLedger,
		SpawnedReports: h.deps.SpawnedReports,
		CollabHub:      h.deps.CollabHub,
		CauseTracker:   h.deps.CauseTracker,
		LetterLedger:   h.deps.LetterLedger,
		SessionOps:     h.deps.SessionOps,
		ListTools:      listFn,
	})
}

func (h *sessionHandler) enforceOwnedSubsessionAction(ctx context.Context, req capgate.Request, action string) error {
	scope := capgate.CapabilityScope(req.Caller, pluginapi.CapSessionsSubsession)
	if !subsessions.IsOwnedSubsessionScope(scope) {
		return nil
	}
	switch action {
	case "launch":
		if h.deps.CollabSubsessionOps == nil {
			return pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are required for scoped launch")
		}
		return nil
	case "start", "wait", "report":
		sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
		if err != nil {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "scoped subsession "+action+" requires explicit owned sessionId")
		}
		return requireOwnedSessionByStore(ctx, h.deps.Store, req.Caller, sid)
	case "list_tools":
		if sid, err := resolvePayloadSessionID(req.Payload, req.SessionID); err == nil && sid != "" {
			return requireOwnedSessionByStore(ctx, h.deps.Store, req.Caller, sid)
		}
		return nil
	default:
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("sessions.subsession action %q denied under scope %q", action, scope))
	}
}

func (h *sessionHandler) handleSubsession(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if err := h.enforceOwnedSubsessionAction(ctx, req, action); err != nil {
		return nil, err
	}
	switch action {
	case "launch", "spawn":
		if h.deps.CollabSubsessionOps != nil {
			return h.collabSubLaunch(ctx, h.deps.CollabSubsessionOps, req)
		}
		if _, err := h.requireOps(); err != nil {
			return nil, err
		}
		return h.subLaunch(ctx, req)
	case "start":
		if h.deps.CollabSubsessionOps != nil {
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
				in.SessionID = pickFirst(in.SessionID, req.SessionID)
				pol, err := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, in.PermissionMode, in.ApprovalScope)
				if err != nil {
					return pluginapi.SubsessionStartResponse{}, err
				}
				in.PermissionMode = pol.PermissionMode
				in.ApprovalScope = pol.ApprovalScope
				return h.deps.CollabSubsessionOps.Start(c, in)
			})
		}
		if _, err := h.requireOps(); err != nil {
			return nil, err
		}
		return h.subStart(ctx, req)
	case "wait":
		if h.deps.CollabSubsessionOps != nil {
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
				if strings.TrimSpace(in.SessionID) == "" && strings.TrimSpace(in.TaskID) == "" {
					in.SessionID = strings.TrimSpace(req.SessionID)
				}
				return h.deps.CollabSubsessionOps.Wait(c, in)
			})
		}
		if _, err := h.requireOps(); err != nil {
			return nil, err
		}
		return h.subWait(ctx, req)
	case "report":
		if h.deps.CollabSubsessionOps != nil {
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
				if strings.TrimSpace(in.SessionID) == "" && strings.TrimSpace(in.TaskID) == "" {
					in.SessionID = strings.TrimSpace(req.SessionID)
				}
				return h.deps.CollabSubsessionOps.Report(c, in)
			})
		}
		if _, err := h.requireOps(); err != nil {
			return nil, err
		}
		return h.subReport(ctx, req)
	case pluginapi.SubsessionActionRegisterTask,
		pluginapi.SubsessionActionUpdateTask,
		pluginapi.SubsessionActionGetTask,
		pluginapi.SubsessionActionListTasks,
		pluginapi.SubsessionActionCancelTask,
		pluginapi.SubsessionActionListTools:
		ops := h.resolveCollabSubsessionOps()
		if ops == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return h.handleCollabSubsessionTaskOrTool(ctx, ops, action, req)
	case subsessions.SubsessionActionReportBack:
		return h.handleCollabSubsessionReportBack(ctx, req)
	case subsessions.SubsessionActionOfferPending:
		return h.handleCollabSubsessionOfferPending(ctx, req)
	case subsessions.SubsessionActionOfferResolved:
		return h.handleCollabSubsessionOfferResolved(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown sessions.subsession action %q", req.Action))
	}
}

func (h *sessionHandler) collabSubLaunch(ctx context.Context, ops subsessions.CollabSubsessionOps, req capgate.Request) (json.RawMessage, error) {
	var in pluginapi.SubsessionLaunchRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	var scopeErr error
	ctx, in, scopeErr = subsessions.PrepareScopedLaunch(ctx, req.Caller, in)
	if scopeErr != nil {
		return nil, scopeErr
	}
	pol, polErr := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, in.PermissionMode, in.ApprovalScope)
	if polErr != nil {
		return nil, polErr
	}
	in.PermissionMode = pol.PermissionMode
	in.ApprovalScope = pol.ApprovalScope
	if strings.TrimSpace(in.Steward) != "" {
		if req.Caller.Manage != pluginapi.StewardManageSessions || !hasCapability(req.Caller, pluginapi.CapSessionManage) {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "session stewardship requires session.manage and manage=sessions")
		}
		ctx = capgate.WithStewardPlugin(ctx, req.Caller.PluginID)
		in.Steward = req.Caller.PluginID
	}
	res, err := ops.Launch(ctx, in)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(res)
}

func (h *sessionHandler) handleCollabSubsessionTaskOrTool(
	ctx context.Context,
	ops subsessions.CollabSubsessionOps,
	action string,
	req capgate.Request,
) (json.RawMessage, error) {
	switch action {
	case pluginapi.SubsessionActionRegisterTask:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
			if strings.TrimSpace(in.Task.Owner) == "" && strings.TrimSpace(req.Caller.PluginID) != "" {
				in.Task.Owner = strings.TrimSpace(req.Caller.PluginID)
			}
			return ops.RegisterTask(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
		})
	case pluginapi.SubsessionActionUpdateTask:
		return invokeWorktreeOp(ctx, req.Payload, ops.UpdateTask)
	case pluginapi.SubsessionActionGetTask:
		return invokeWorktreeOp(ctx, req.Payload, ops.GetTask)
	case pluginapi.SubsessionActionListTasks:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error) {
			if !in.IncludeAll && strings.TrimSpace(in.ParentSessionID) == "" {
				in.ParentSessionID = strings.TrimSpace(req.SessionID)
			}
			return ops.ListTasks(c, in)
		})
	case pluginapi.SubsessionActionCancelTask:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error) {
			if in.CancelAll && strings.TrimSpace(in.ParentSessionID) == "" {
				in.ParentSessionID = strings.TrimSpace(req.SessionID)
			}
			return ops.CancelTask(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
		})
	case pluginapi.SubsessionActionListTools:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error) {
			in.SessionID = pickFirst(in.SessionID, req.SessionID)
			return ops.ListTools(c, in)
		})
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown sessions.subsession action %q", action))
	}
}

func (h *sessionHandler) handleCollabSubsessionReportBack(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in subsessions.SubsessionReportBackRequest) (subsessions.SubsessionReportBackResponse, error) {
		in.SessionID = pickFirst(in.SessionID, req.SessionID)
		deps := subsessions.ReportBackDeps{
			Store:          h.deps.Store,
			Hub:            h.deps.CollabHub,
			SpawnedReports: h.deps.SpawnedReports,
			CauseTracker:   h.deps.CauseTracker,
			LetterLedger:   h.deps.LetterLedger,
		}
		if coord, ok := h.deps.CollabSubsessionOps.(*subsessions.DefaultCollabSubsessionCoordinator); ok && coord != nil {
			snap := coord.ReportBackDepsSnapshot()
			if snap.Store != nil {
				deps.Store = snap.Store
			}
			if snap.Hub != nil {
				deps.Hub = snap.Hub
			}
			if snap.SpawnedReports != nil {
				deps.SpawnedReports = snap.SpawnedReports
			}
			if snap.CauseTracker != nil {
				deps.CauseTracker = snap.CauseTracker
			}
			if snap.LetterLedger != nil {
				deps.LetterLedger = snap.LetterLedger
			}
			if snap.Now != nil {
				deps.Now = snap.Now
			}
		}
		return subsessions.DispatchSpawnedReportBack(c, deps, in)
	})
}

func (h *sessionHandler) handleCollabSubsessionOfferPending(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in subsessions.SubsessionOfferPendingRequest) (subsessions.SubsessionOfferPendingResponse, error) {
		in.SessionID = pickFirst(in.SessionID, req.SessionID)
		if coord, ok := h.deps.CollabSubsessionOps.(*subsessions.DefaultCollabSubsessionCoordinator); ok && coord != nil {
			return coord.OfferPending(c, in)
		}
		return (&subsessions.DefaultCollabSubsessionCoordinator{}).OfferPending(c, in)
	})
}

func (h *sessionHandler) handleCollabSubsessionOfferResolved(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in subsessions.SubsessionOfferResolvedRequest) (subsessions.SubsessionOfferResolvedResponse, error) {
		in.SessionID = pickFirst(in.SessionID, req.SessionID)
		if coord, ok := h.deps.CollabSubsessionOps.(*subsessions.DefaultCollabSubsessionCoordinator); ok && coord != nil {
			return coord.OfferResolved(c, in)
		}
		return (&subsessions.DefaultCollabSubsessionCoordinator{}).OfferResolved(c, in)
	})
}

func (h *sessionHandler) subLaunch(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := capimpl.DecodePayload(req.Payload, &obj); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(req.Payload)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	cp := append(json.RawMessage(nil), trimmed...)
	var launch struct {
		Steward        string `json:"steward"`
		PermissionMode string `json:"permissionMode"`
		ApprovalScope  string `json:"approvalScope"`
	}
	if err := json.Unmarshal(cp, &launch); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid launch params")
	}
	pol, err := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, launch.PermissionMode, launch.ApprovalScope)
	if err != nil {
		return nil, err
	}
	cp = rewriteLaunchPolicyFields(cp, obj, pol)
	if launch.Steward != "" {
		if req.Caller.Manage != pluginapi.StewardManageSessions || !hasCapability(req.Caller, pluginapi.CapSessionManage) {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "session stewardship requires session.manage and manage=sessions")
		}
		ctx = capgate.WithStewardPlugin(ctx, req.Caller.PluginID)
	}
	res, err := h.deps.SessionOps.LaunchSession(ctx, cp)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return sessMarshalLaunchResult(res)
}

func rewriteLaunchPolicyFields(raw json.RawMessage, obj map[string]json.RawMessage, pol subsessions.LaunchPolicy) json.RawMessage {
	if obj == nil {
		return raw
	}
	changed := false
	hasPerm := false
	hasScope := false
	// Go json.Unmarshal 大小写不敏感，必须清除全部大小写变体键后再回写规范小写字段，防止绕过策略清洗与命名空间隔离。
	for k := range obj {
		if strings.EqualFold(k, "permissionMode") {
			delete(obj, k)
			hasPerm = true
			changed = true
			continue
		}
		if strings.EqualFold(k, "approvalScope") {
			delete(obj, k)
			hasScope = true
			changed = true
		}
	}
	if hasPerm && pol.PermissionMode != "" {
		if encoded, err := json.Marshal(pol.PermissionMode); err == nil {
			obj["permissionMode"] = encoded
		}
	}
	if hasScope && pol.ApprovalScope != "" {
		if encoded, err := json.Marshal(pol.ApprovalScope); err == nil {
			obj["approvalScope"] = encoded
		}
	}
	if !changed {
		return raw
	}
	rebuilt, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return rebuilt
}

func (h *sessionHandler) subStart(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		SessionID      *string `json:"sessionId,omitempty"`
		Prompt         string  `json:"prompt"`
		Text           string  `json:"text,omitempty"`
		PermissionMode string  `json:"permissionMode,omitempty"`
		ApprovalScope  string  `json:"approvalScope,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	prompt, err := validateText(pickFirst(in.Prompt, in.Text), "subsession start")
	if err != nil {
		return nil, err
	}
	pol, err := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, in.PermissionMode, in.ApprovalScope)
	if err != nil {
		return nil, err
	}
	if err := subsessions.ApplyLaunchPolicy(ctx, h.deps.Store, sid, pol); err != nil {
		return nil, err
	}
	res, err := h.deps.SessionOps.StartSession(ctx, sid, prompt)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "result": res})
}

func (h *sessionHandler) subWait(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
		TimeoutMs *int64  `json:"timeoutMs,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	timeout := sessDefaultWaitTimeout
	if in.TimeoutMs != nil {
		if *in.TimeoutMs <= 0 || *in.TimeoutMs > sessMaxWaitTimeoutMs {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("timeoutMs must be in (0, %d]", sessMaxWaitTimeoutMs))
		}
		timeout = time.Duration(*in.TimeoutMs) * time.Millisecond
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := h.deps.SessionOps.WaitSession(waitCtx, sid, timeout)
	if err != nil {
		return nil, capimpl.MapErr(waitCtx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"sessionId": sid, "result": res})
}

func (h *sessionHandler) subReport(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
	if err != nil {
		return nil, err
	}
	rep, err := h.deps.SessionOps.ReportSession(ctx, sid)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"sessionId": sid, "report": rep})
}

func (h *sessionHandler) writeCompact(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	var in sessRefPayload
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	instr := strings.TrimSpace(in.Instructions)
	if len(instr) > sessMaxCompactBytes || strings.ContainsRune(instr, 0) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid compact instructions")
	}
	res, err := ops.CompactSession(ctx, sid, instr)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "result": res})
}

func (h *sessionHandler) writeSteer(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
		Text      string  `json:"text"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	text, err := validateText(in.Text, "steer")
	if err != nil {
		return nil, err
	}
	if err := ops.SteerSession(ctx, sid, text); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid})
}

func (h *sessionHandler) writeSend(ctx context.Context, req capgate.Request, forceDraft bool) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
		Text      string  `json:"text"`
		Draft     bool    `json:"draft,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	text, err := validateText(in.Text, "send")
	if err != nil {
		return nil, err
	}
	if forceDraft || in.Draft {
		if err := ops.DraftSession(ctx, sid, text); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "turnId": "", "drafted": true})
	}
	turnID, err := ops.SendSession(ctx, sid, text)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "turnId": turnID, "drafted": false})
}

func (h *sessionHandler) writeStop(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := ops.StopSession(ctx, sid); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid})
}

func sessMarshalLaunchResult(res any) (json.RawMessage, error) {
	if res == nil {
		return capimpl.MarshalJSON(map[string]any{"ok": true})
	}
	switch v := res.(type) {
	case string:
		return capimpl.MarshalJSON(map[string]any{"sessionId": v})
	case session.Summary:
		return capimpl.MarshalJSON(map[string]any{"sessionId": v.ID, "session": v})
	case *session.Summary:
		if v == nil {
			return capimpl.MarshalJSON(map[string]any{"ok": true})
		}
		return capimpl.MarshalJSON(map[string]any{"sessionId": v.ID, "session": v})
	}
	raw, err := capimpl.MarshalJSON(res)
	if err != nil {
		return nil, err
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '{' {
		return raw, nil
	}
	return capimpl.MarshalJSON(map[string]any{"result": res})
}

func hasCapability(caller capgate.CallerIdentity, capability pluginapi.Capability) bool {
	for _, grant := range caller.Capabilities {
		if grant.Name == capability {
			return true
		}
	}
	return false
}

// SessionStewardFromContext 暴露可信能力路由确认的单会话代管归属，供桌面适配器落盘。
func SessionStewardFromContext(ctx context.Context) string {
	return capgate.StewardPluginFromContext(ctx)
}

// ToolMetasToSubsessionTools 将宿主通用工具元数据列表转换为带读写/变更分类的 SubsessionToolInfo 列表。
func ToolMetasToSubsessionTools(metas []ToolMetaSummary) []pluginapi.SubsessionToolInfo {
	out := make([]pluginapi.SubsessionToolInfo, 0, len(metas))
	for _, m := range metas {
		mut := subsessions.IsWriteOrExecToolName(m.Name, m.Category) || strings.EqualFold(strings.TrimSpace(m.Kind), "edit")
		ro := !mut && subsessions.IsKnownReadOnlyToolName(m.Name)
		out = append(out, pluginapi.SubsessionToolInfo{
			Name:     m.Name,
			Source:   m.Kind,
			PluginID: m.Plugin,
			Category: m.Category,
			ReadOnly: ro,
			Mutating: mut,
		})
	}
	return out
}
