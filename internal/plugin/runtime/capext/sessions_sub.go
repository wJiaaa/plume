// sessions_sub.go 实现子会话生命周期能力网关（sessions.subsession：launch/start/wait/report/task/tools/offer）
// 与会话压缩、插话、发信/写草稿及停止能力；子会话动作全部走 CollabSubsessionOps 单一权威协作轨道，
// 不再保留旧 SessionOps 回退四分支与零值 Offer 兜底。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

type sessRefPayload struct {
	SessionID    *string `json:"sessionId,omitempty"`
	JobID        string  `json:"jobId,omitempty"`
	WakeupID     string  `json:"wakeupId,omitempty"`
	Instructions string  `json:"instructions,omitempty"`
}

func (h *sessionHandler) enforceOwnedSubsessionAction(ctx context.Context, req capgate.Request, action string) error {
	scope := capgate.CapabilityScope(req.Caller, pluginapi.CapSessionsSubsession)
	if !subsessions.IsOwnedSubsessionScope(scope) {
		return nil
	}
	switch action {
	case pluginapi.SubsessionActionLaunch:
		if h.deps.CollabSubsessionOps == nil {
			return pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are required for scoped launch")
		}
		return nil
	case pluginapi.SubsessionActionStart, pluginapi.SubsessionActionWait, pluginapi.SubsessionActionReport:
		sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
		if err != nil {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "scoped subsession "+action+" requires explicit owned sessionId")
		}
		return requireOwnedSessionByStore(ctx, h.deps.Store, req.Caller, sid)
	case pluginapi.SubsessionActionListTools:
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
	case pluginapi.SubsessionActionLaunch:
		if h.deps.CollabSubsessionOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return h.collabSubLaunch(ctx, h.deps.CollabSubsessionOps, req)
	case pluginapi.SubsessionActionStart:
		if h.deps.CollabSubsessionOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
			in.SessionID = pickFirst(in.SessionID, req.SessionID)
			pol, err := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, in.PermissionMode, in.ApprovalScope, in.PeerInbound)
			if err != nil {
				return pluginapi.SubsessionStartResponse{}, err
			}
			in.PermissionMode = pol.PermissionMode
			in.ApprovalScope = pol.ApprovalScope
			in.PeerInbound = pol.PeerInbound
			return h.deps.CollabSubsessionOps.Start(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
		})
	case pluginapi.SubsessionActionWait:
		if h.deps.CollabSubsessionOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
			if strings.TrimSpace(in.SessionID) == "" && strings.TrimSpace(in.TaskID) == "" {
				in.SessionID = strings.TrimSpace(req.SessionID)
			}
			return h.deps.CollabSubsessionOps.Wait(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
		})
	case pluginapi.SubsessionActionReport:
		if h.deps.CollabSubsessionOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
			if strings.TrimSpace(in.SessionID) == "" && strings.TrimSpace(in.TaskID) == "" {
				in.SessionID = strings.TrimSpace(req.SessionID)
			}
			return h.deps.CollabSubsessionOps.Report(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
		})
	case pluginapi.SubsessionActionRegisterTask,
		pluginapi.SubsessionActionUpdateTask,
		pluginapi.SubsessionActionGetTask,
		pluginapi.SubsessionActionListTasks,
		pluginapi.SubsessionActionCancelTask,
		pluginapi.SubsessionActionListTools:
		if h.deps.CollabSubsessionOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession operations are not configured")
		}
		return h.handleCollabSubsessionTaskOrTool(ctx, h.deps.CollabSubsessionOps, action, req)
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
	// 无条件注入调用方插件身份，确保非 owned-* 作用域的派生也能命中声明式角色边界与默认角色收紧。
	ctx = subsessions.WithCollabCallerPlugin(ctx, req.Caller.PluginID)
	var scopeErr error
	ctx, in, scopeErr = subsessions.PrepareScopedLaunch(ctx, req.Caller, in)
	if scopeErr != nil {
		return nil, scopeErr
	}
	pol, polErr := subsessions.NormalizeLaunchPolicy(req.Caller.PluginID, in.PermissionMode, in.ApprovalScope, in.PeerInbound)
	if polErr != nil {
		return nil, polErr
	}
	in.PermissionMode = pol.PermissionMode
	in.ApprovalScope = pol.ApprovalScope
	in.PeerInbound = pol.PeerInbound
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
	callerID := strings.TrimSpace(req.Caller.PluginID)
	switch action {
	case pluginapi.SubsessionActionRegisterTask:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
			if callerID != "" {
				if reqOwner := strings.TrimSpace(in.Task.Owner); reqOwner != "" && reqOwner != callerID {
					return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(
						pluginapi.CodePermissionDenied,
						fmt.Sprintf("cannot register task under foreign owner %q", reqOwner),
					)
				}
				in.Task.Owner = callerID
			}
			return ops.RegisterTask(subsessions.WithCollabCallerPlugin(c, callerID), in)
		})
	case pluginapi.SubsessionActionUpdateTask:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error) {
			return ops.UpdateTask(subsessions.WithCollabCallerPlugin(c, callerID), in)
		})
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
			return ops.CancelTask(subsessions.WithCollabCallerPlugin(c, callerID), in)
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

func (h *sessionHandler) handleCollabSubsessionOfferPending(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	offerOps, ok := h.deps.CollabSubsessionOps.(subsessions.OfferOps)
	if !ok || offerOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession offer operations are not configured")
	}
	return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in subsessions.SubsessionOfferPendingRequest) (subsessions.SubsessionOfferPendingResponse, error) {
		in.SessionID = pickFirst(in.SessionID, req.SessionID)
		if strings.TrimSpace(in.Owner) == "" {
			in.Owner = strings.TrimSpace(req.Caller.PluginID)
		}
		return offerOps.OfferPending(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
	})
}

func (h *sessionHandler) handleCollabSubsessionOfferResolved(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	offerOps, ok := h.deps.CollabSubsessionOps.(subsessions.OfferOps)
	if !ok || offerOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "collab subsession offer operations are not configured")
	}
	return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in subsessions.SubsessionOfferResolvedRequest) (subsessions.SubsessionOfferResolvedResponse, error) {
		in.SessionID = pickFirst(in.SessionID, req.SessionID)
		return offerOps.OfferResolved(subsessions.WithCollabCallerPlugin(c, req.Caller.PluginID), in)
	})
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
