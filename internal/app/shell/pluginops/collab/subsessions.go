// subsessions.go 将 capext 外部插件协议（CollabSubsessionOps / OfferOps / ParentQueueOps）
// 以极薄 DTO 转换直连至唯一的 L3 原生协作服务 turnctl/collab.Service，彻底消除双轨实现。
package collab

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

// BindCapextDeps 将 L3 原生协作服务经极薄协议适配器绑定至 capext.Deps。
func (h *Host) BindCapextDeps(deps *capext.Deps, store *session.Store) {
	if h == nil || h.Service == nil || deps == nil {
		return
	}
	if store != nil {
		h.Service.SetStoreOverride(store)
	}
	deps.WorktreeCoord = h.deps.WorktreeCoord
	deps.StopSessionSync = h.StopSessionExpectedTurnSync
	if h.rt != nil && h.rt.Collab != nil {
		c := h.rt.Collab
		deps.TaskLedger = c.Tasks()
		deps.SpawnedReports = c.SpawnedReports()
		if deps.PeerOps != nil {
			peerOps := deps.PeerOps
			c.SetApprovalProbe(func(ctx context.Context, sessionIDs []string) map[string]bool {
				live := peerOps.LiveStatuses(ctx, sessionIDs)
				if len(live) == 0 {
					return nil
				}
				waiting := make(map[string]bool, len(live))
				for sid, info := range live {
					if info.WaitingApproval {
						waiting[sid] = true
					}
				}
				return waiting
			})
		}
	}
	var listToolsFn func(context.Context, string) ([]turncollab.ToolMetaSummary, error)
	if rawList := deps.ListTools; rawList != nil {
		listToolsFn = func(ctx context.Context, sid string) ([]turncollab.ToolMetaSummary, error) {
			metas, err := rawList(ctx, sid)
			if err != nil {
				return nil, err
			}
			out := make([]turncollab.ToolMetaSummary, len(metas))
			for i, m := range metas {
				out[i] = turncollab.ToolMetaSummary{Name: m.Name, Kind: m.Kind, Plugin: m.Plugin, Category: m.Category}
			}
			return out, nil
		}
	}
	var liveStatusesFn func(context.Context, []string) map[string]turncollab.PeerLiveInfo
	var onLetterSentFn func(delivery.PeerLetter, delivery.LetterReceipt)
	if peerOps := deps.PeerOps; peerOps != nil {
		liveStatusesFn = func(ctx context.Context, ids []string) map[string]turncollab.PeerLiveInfo {
			raw := peerOps.LiveStatuses(ctx, ids)
			out := make(map[string]turncollab.PeerLiveInfo, len(raw))
			for id, info := range raw {
				out[id] = turncollab.PeerLiveInfo{
					Running: info.Running, WaitingApproval: info.WaitingApproval, WaitingReason: info.WaitingReason,
					ActiveTurnID: info.ActiveTurnID, Permission: info.Permission, InboundPolicy: info.InboundPolicy,
					WorktreeBranch: info.WorktreeBranch, CurrentTodo: info.CurrentTodo,
				}
			}
			return out
		}
		onLetterSentFn = peerOps.OnLetterSent
	}
	h.Service.BindRuntimeCallbacks(listToolsFn, liveStatusesFn, onLetterSentFn)

	deps.CollabSubsessionOps = &capextSubsessionAdapter{svc: h.Service}
	deps.ParentQueueOps = &capextParentQueueAdapter{svc: h.Service}
	deps.PeerSessionOps = &capextPeerAdapter{svc: h.Service}
}

type capextSubsessionAdapter struct {
	svc *turncollab.Service
}

var (
	_ subsessions.CollabSubsessionOps = (*capextSubsessionAdapter)(nil)
	_ subsessions.OfferOps            = (*capextSubsessionAdapter)(nil)
)

func (a *capextSubsessionAdapter) Launch(ctx context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error) {
	scope := subsessions.ScopeFlagsFromContext(ctx)
	var taskOrigin delivery.TaskOrigin
	if strings.EqualFold(strings.TrimSpace(req.Owner), collabsidechat.PluginID) {
		taskOrigin = delivery.TaskOriginSidechat
	}
	res, err := a.svc.Launch(ctx, turncollab.LaunchRequest{
		CallerOwner:        subsessions.CollabCallerPluginFromContext(ctx),
		ParentSessionID:    req.ParentSessionID,
		ProjectID:          req.ProjectID,
		CWD:                req.CWD,
		Owner:              req.Owner,
		Kind:               req.Kind,
		TaskOrigin:         taskOrigin,
		Title:              req.Title,
		Name:               req.Name,
		Prompt:             req.Prompt,
		Model:              req.Model,
		ThinkingEffort:     req.ThinkingEffort,
		PinModel:           req.PinModel,
		StartTurn:          req.StartTurn,
		ForkFromSessionID:  req.ForkFromSessionID,
		ForkUpToSeq:        req.ForkUpToSeq,
		UseWorktree:        req.UseWorktree,
		WorktreeBranch:     req.WorktreeBranch,
		WorktreeBase:       req.WorktreeBase,
		RunWorktreeInit:    req.RunWorktreeInit,
		ReportBack:         req.ReportBack,
		OriginLabel:        req.OriginLabel,
		CallIn:             req.CallIn,
		Role:               req.Role,
		ReadOnly:           req.ReadOnly,
		ToolAllowlist:      req.ToolAllowlist,
		ToolDenylist:       req.ToolDenylist,
		SystemPromptAppend: req.SystemPromptAppend,
		TaskID:             req.TaskID,
		ToolCallID:         req.ToolCallID,
		Description:        req.Description,
		Steward:            req.Steward,
		PermissionMode:     req.PermissionMode,
		ApprovalScope:      req.ApprovalScope,
		PeerInbound:        req.PeerInbound,
		ScopeFlags: turncollab.ScopeFlags{
			Restricted:      scope.Restricted,
			ReadOnly:        scope.ReadOnly,
			IsolatedContext: scope.IsolatedContext,
			RequireWorktree: scope.RequireWorktree,
		},
	})
	if err != nil {
		return pluginapi.SubsessionLaunchResponse{}, mapCollabErr(ctx, err)
	}
	var taskSnap *pluginapi.CollabTaskSnapshot
	if res.Task != nil {
		snap := taskRecordToAPI(*res.Task)
		taskSnap = &snap
	}
	return pluginapi.SubsessionLaunchResponse{
		OK: true, SessionID: res.SessionID, ParentSessionID: res.ParentSessionID, TaskID: res.TaskID,
		Title: res.Title, Name: res.Name, CWD: res.CWD, Model: res.Model,
		WorktreePath: res.WorktreePath, WorktreeBranch: res.WorktreeBranch, WorktreeBase: res.WorktreeBase,
		TurnID: res.TurnID, Task: taskSnap,
	}, nil
}

func (a *capextSubsessionAdapter) Start(ctx context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
	res, err := a.svc.Start(ctx, turncollab.StartRequest{
		CallerOwner:    subsessions.CollabCallerPluginFromContext(ctx),
		SessionID:      req.SessionID,
		Prompt:         req.Prompt,
		Model:          req.Model,
		ThinkingEffort: req.ThinkingEffort,
		IsContinue:     req.IsContinue,
		Steer:          req.Steer,
		TaskID:         req.TaskID,
		PermissionMode: req.PermissionMode,
		ApprovalScope:  req.ApprovalScope,
		PeerInbound:    req.PeerInbound,
	})
	if err != nil {
		return pluginapi.SubsessionStartResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.SubsessionStartResponse{
		OK: true, SessionID: res.SessionID, TurnID: res.TurnID, Steered: res.Steered,
	}, nil
}

func (a *capextSubsessionAdapter) Wait(ctx context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
	res, err := a.svc.Wait(ctx, turncollab.WaitRequest{
		SessionID: req.SessionID, TaskID: req.TaskID, TimeoutMs: req.TimeoutMs,
	})
	if err != nil {
		return pluginapi.SubsessionWaitResponse{}, mapCollabErr(ctx, err)
	}
	out := pluginapi.SubsessionWaitResponse{
		SessionID: res.SessionID, TaskID: res.TaskID, State: pluginapi.CollabTaskState(res.State), TimedOut: res.TimedOut,
	}
	if res.Task != nil {
		snap := taskRecordToAPI(*res.Task)
		out.Task = &snap
	}
	return out, nil
}

func (a *capextSubsessionAdapter) Report(ctx context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
	res, err := a.svc.Report(ctx, turncollab.ReportRequest{SessionID: req.SessionID, TaskID: req.TaskID})
	if err != nil {
		return pluginapi.SubsessionReportResponse{}, mapCollabErr(ctx, err)
	}
	out := pluginapi.SubsessionReportResponse{
		SessionID: res.SessionID, TaskID: res.TaskID, State: pluginapi.CollabTaskState(res.State),
		Summary: res.Summary, ResultText: res.ResultText, ChangedFiles: res.ChangedFiles,
	}
	if res.Task != nil {
		snap := taskRecordToAPI(*res.Task)
		out.Task = &snap
	}
	return out, nil
}

func (a *capextSubsessionAdapter) RegisterTask(ctx context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
	saved, ver, err := a.svc.RegisterTask(ctx, subsessions.CollabCallerPluginFromContext(ctx), apiToTaskRecord(req.Task))
	if err != nil {
		return pluginapi.SubsessionRegisterTaskResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.SubsessionRegisterTaskResponse{Task: taskRecordToAPI(saved), Version: ver}, nil
}

func (a *capextSubsessionAdapter) UpdateTask(ctx context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error) {
	saved, ver, err := a.svc.UpdateTask(ctx, subsessions.CollabCallerPluginFromContext(ctx), turncollab.UpdateTaskRequest{
		TaskID: req.TaskID, ParentSessionID: req.ParentSessionID, ChildSessionID: req.ChildSessionID,
		State: delivery.TaskState(req.State), StopReason: req.StopReason, Error: req.Error,
		ResultText: req.ResultText, Yielded: req.Yielded, YieldWarnings: req.YieldWarnings,
		Resumable: req.Resumable, Reported: req.Reported, ResumedCount: req.ResumedCount,
		CurrentActivity: req.CurrentActivity, ToolCallCount: req.ToolCallCount,
		ActivityLog: req.ActivityLog, AppendActivity: req.AppendActivity,
		AppendPrompt: req.AppendPrompt, MemoryOnly: req.MemoryOnly,
	})
	if err != nil {
		return pluginapi.SubsessionUpdateTaskResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.SubsessionUpdateTaskResponse{Task: taskRecordToAPI(saved), Version: ver}, nil
}

func (a *capextSubsessionAdapter) GetTask(ctx context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error) {
	rec, found, err := a.svc.GetTask(ctx, turncollab.GetTaskRequest{
		TaskID: req.TaskID, ParentSessionID: req.ParentSessionID,
		ChildSessionID: req.ChildSessionID, ToolCallID: req.ToolCallID, Query: req.Query,
	})
	if err != nil {
		return pluginapi.SubsessionGetTaskResponse{}, mapCollabErr(ctx, err)
	}
	if !found {
		return pluginapi.SubsessionGetTaskResponse{Found: false}, nil
	}
	snap := taskRecordToAPI(rec)
	return pluginapi.SubsessionGetTaskResponse{Found: true, Task: &snap}, nil
}

func (a *capextSubsessionAdapter) ListTasks(ctx context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error) {
	recs, ver, err := a.svc.ListTasks(ctx, turncollab.ListTasksRequest{
		ParentSessionID: req.ParentSessionID, Owner: req.Owner,
		Origin: delivery.TaskOrigin(req.Origin), State: delivery.TaskState(req.State),
		ActiveOnly: req.ActiveOnly, IncludeAll: req.IncludeAll,
	})
	if err != nil {
		return pluginapi.SubsessionListTasksResponse{}, mapCollabErr(ctx, err)
	}
	out := make([]pluginapi.CollabTaskSnapshot, len(recs))
	for i, r := range recs {
		out[i] = taskRecordToAPI(r)
	}
	return pluginapi.SubsessionListTasksResponse{ParentSessionID: strings.TrimSpace(req.ParentSessionID), Tasks: out, Version: ver}, nil
}

func (a *capextSubsessionAdapter) CancelTask(ctx context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error) {
	res, err := a.svc.CancelTask(ctx, subsessions.CollabCallerPluginFromContext(ctx), turncollab.CancelTaskRequest{
		TaskID: req.TaskID, ParentSessionID: req.ParentSessionID, ChildSessionID: req.ChildSessionID,
		Reason: req.Reason, StopSession: req.StopSession, CancelAll: req.CancelAll,
	})
	if err != nil {
		return pluginapi.SubsessionCancelTaskResponse{}, mapCollabErr(ctx, err)
	}
	out := pluginapi.SubsessionCancelTaskResponse{
		OK: true, Cancelled: res.Cancelled, CancelledIDs: res.CancelledIDs,
		StopErrors: res.StopErrors, Version: res.Version,
	}
	if res.Task != nil {
		snap := taskRecordToAPI(*res.Task)
		out.Task = &snap
	}
	return out, nil
}

func (a *capextSubsessionAdapter) ListTools(ctx context.Context, req pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error) {
	tools, err := a.svc.ListTools(ctx, turncollab.ListToolsRequest{
		SessionID: req.SessionID, ReadOnly: req.ReadOnly, IncludeMCP: req.IncludeMCP,
		Allowlist: req.Allowlist, Denylist: req.Denylist,
	})
	if err != nil {
		return pluginapi.SubsessionListToolsResponse{}, mapCollabErr(ctx, err)
	}
	out := make([]pluginapi.SubsessionToolInfo, len(tools))
	for i, t := range tools {
		out[i] = pluginapi.SubsessionToolInfo{
			Name: t.Name, Source: t.Source, PluginID: t.PluginID,
			Category: t.Category, ReadOnly: t.ReadOnly, Mutating: t.Mutating,
		}
	}
	return pluginapi.SubsessionListToolsResponse{Tools: out}, nil
}

func (a *capextSubsessionAdapter) OfferPending(ctx context.Context, req subsessions.SubsessionOfferPendingRequest) (subsessions.SubsessionOfferPendingResponse, error) {
	owner := cmp.Or(strings.TrimSpace(req.Owner), subsessions.CollabCallerPluginFromContext(ctx))
	if err := a.svc.OfferPending(ctx, turncollab.OfferPendingRequest{
		OfferID: req.OfferID, ToolCallID: req.ToolCallID, SessionID: req.SessionID,
		Owner: owner, Title: req.Title, WaitingText: req.WaitingText, ExpiresAtUnixMs: req.ExpiresAtUnixMs,
	}); err != nil {
		return subsessions.SubsessionOfferPendingResponse{}, mapCollabErr(ctx, err)
	}
	return subsessions.SubsessionOfferPendingResponse{OK: true, OfferID: strings.TrimSpace(req.OfferID)}, nil
}

func (a *capextSubsessionAdapter) OfferResolved(ctx context.Context, req subsessions.SubsessionOfferResolvedRequest) (subsessions.SubsessionOfferResolvedResponse, error) {
	if err := a.svc.OfferResolved(ctx, turncollab.OfferResolvedRequest{
		OfferID: req.OfferID, SessionID: req.SessionID, Reason: req.Reason,
	}); err != nil {
		return subsessions.SubsessionOfferResolvedResponse{}, mapCollabErr(ctx, err)
	}
	return subsessions.SubsessionOfferResolvedResponse{OK: true, OfferID: strings.TrimSpace(req.OfferID)}, nil
}

type capextParentQueueAdapter struct {
	svc *turncollab.Service
}

var _ capext.ParentQueueOps = (*capextParentQueueAdapter)(nil)

func (p *capextParentQueueAdapter) Enqueue(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	res, err := p.svc.EnqueueParent(ctx, fromPlugin, apiToParentEnqueueReq(req))
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, mapCollabErr(ctx, err)
	}
	return parentEnqueueResToAPI(res), nil
}

func (p *capextParentQueueAdapter) Send(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	res, err := p.svc.SendParent(ctx, fromPlugin, apiToParentEnqueueReq(req))
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, mapCollabErr(ctx, err)
	}
	return parentEnqueueResToAPI(res), nil
}

func (p *capextParentQueueAdapter) Steer(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	res, err := p.svc.SteerParent(ctx, fromPlugin, apiToParentEnqueueReq(req))
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, mapCollabErr(ctx, err)
	}
	return parentEnqueueResToAPI(res), nil
}

func (p *capextParentQueueAdapter) Clear(ctx context.Context, req pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error) {
	res, err := p.svc.ClearParentQueue(ctx, turncollab.ParentClearRequest{
		ParentSessionID: cmp.Or(strings.TrimSpace(req.ParentSessionID), strings.TrimSpace(req.SessionID)),
		QueueItemID:     req.QueueItemID, ChildID: req.ChildID, TaskID: req.TaskID, Origin: req.Origin,
	})
	if err != nil {
		return pluginapi.ParentEnqueueClearResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.ParentEnqueueClearResponse{
		OK: true, ParentSessionID: res.ParentSessionID, SessionID: res.ParentSessionID,
		Cleared: res.Cleared, RemovedIDs: res.RemovedIDs, QueueLen: res.QueueLen,
	}, nil
}

func (p *capextParentQueueAdapter) List(ctx context.Context, req pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error) {
	res, err := p.svc.ListParentQueue(ctx, turncollab.ParentListRequest{
		ParentSessionID: cmp.Or(strings.TrimSpace(req.ParentSessionID), strings.TrimSpace(req.SessionID)),
		ChildID:         req.ChildID, Origin: req.Origin,
	})
	if err != nil {
		return pluginapi.ParentEnqueueListResponse{}, mapCollabErr(ctx, err)
	}
	items := make([]pluginapi.ParentEnqueueItem, len(res.Items))
	for i, it := range res.Items {
		tid := ""
		if it.Delivery != nil {
			tid = strings.TrimSpace(it.Delivery.ToolCallID)
		}
		items[i] = pluginapi.ParentEnqueueItem{
			QueueItemID: it.ID, Text: it.Text, Title: it.Preview, DisplayText: it.DisplayText,
			Origin: it.Origin, ChildID: it.ChildID, TaskID: tid,
			FromPlugin: it.FromPlugin, Steered: it.Steered, CreatedAt: it.CreatedAt,
		}
	}
	return pluginapi.ParentEnqueueListResponse{
		ParentSessionID: res.ParentSessionID, SessionID: res.ParentSessionID, Items: items, QueueLen: res.QueueLen,
	}, nil
}

func apiToParentEnqueueReq(req pluginapi.ParentEnqueueRequest) turncollab.ParentEnqueueRequest {
	return turncollab.ParentEnqueueRequest{
		ParentSessionID: cmp.Or(strings.TrimSpace(req.ParentSessionID), strings.TrimSpace(req.SessionID)),
		Text:            req.Text, Title: req.Title, DisplayText: req.DisplayText,
		Origin: req.Origin, ChildID: req.ChildID, TaskID: req.TaskID,
		DeliverMode: string(req.DeliverMode), Steer: req.Steer, PumpIfIdle: req.PumpIfIdle,
	}
}

func parentEnqueueResToAPI(res turncollab.ParentEnqueueResult) pluginapi.ParentEnqueueResponse {
	return pluginapi.ParentEnqueueResponse{
		OK: true, ParentSessionID: res.ParentSessionID, SessionID: res.ParentSessionID,
		QueueItemID: res.QueueItemID, TurnID: res.TurnID, Queued: res.Queued,
		Pumped: res.Pumped, QueueLen: res.QueueLen,
	}
}

func taskRecordToAPI(r delivery.TaskRecord) pluginapi.CollabTaskSnapshot {
	cp := r.Clone()
	return pluginapi.CollabTaskSnapshot{
		ID: cp.ID, ParentSessionID: cp.ParentSessionID, ChildSessionID: cp.ChildSessionID,
		ToolCallID: cp.ToolCallID, Owner: cp.Owner, Origin: pluginapi.CollabTaskOrigin(cp.Origin),
		Agent: cp.Agent, Description: cp.Description, Prompt: cp.Prompt, CWD: cp.CWD,
		Model: cp.Model, Thinking: cp.Thinking, PinModel: cp.PinModel, State: pluginapi.CollabTaskState(cp.State),
		StopReason: cp.StopReason, Error: cp.Error, ResultText: cp.ResultText, Yielded: cp.Yielded,
		YieldWarnings: cp.YieldWarnings, Resumable: cp.Resumable, Reported: cp.Reported,
		ResumedCount: cp.ResumedCount, Provider: cp.Provider, NativeID: cp.NativeID,
		NativeTurnID: cp.NativeTurnID, CurrentActivity: cp.CurrentActivity, ToolCallCount: cp.ToolCallCount,
		ActivityLog: cp.ActivityLog, CreatedAt: cp.CreatedAt, StartedAt: cp.StartedAt,
		UpdatedAt: cp.UpdatedAt, FinishedAt: cp.FinishedAt,
	}
}

func apiToTaskRecord(s pluginapi.CollabTaskSnapshot) delivery.TaskRecord {
	var rep *bool
	if s.Reported != nil {
		v := *s.Reported
		rep = &v
	}
	return delivery.TaskRecord{
		ID: s.ID, ParentSessionID: s.ParentSessionID, ChildSessionID: s.ChildSessionID,
		ToolCallID: s.ToolCallID, Owner: s.Owner, Origin: delivery.TaskOrigin(s.Origin),
		Agent: s.Agent, Description: s.Description, Prompt: s.Prompt, CWD: s.CWD,
		Model: s.Model, Thinking: s.Thinking, PinModel: s.PinModel, State: delivery.TaskState(s.State),
		StopReason: s.StopReason, Error: s.Error, ResultText: s.ResultText,
		Yielded: slices.Clone(s.Yielded), YieldWarnings: slices.Clone(s.YieldWarnings),
		Resumable: s.Resumable, Reported: rep, ResumedCount: s.ResumedCount, Provider: s.Provider,
		NativeID: s.NativeID, NativeTurnID: s.NativeTurnID, CurrentActivity: s.CurrentActivity,
		ToolCallCount: s.ToolCallCount, ActivityLog: slices.Clone(s.ActivityLog),
		CreatedAt: s.CreatedAt, StartedAt: s.StartedAt, UpdatedAt: s.UpdatedAt, FinishedAt: s.FinishedAt,
	}
}

func mapCollabErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, turncollab.ErrInvalidArgument):
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	case errors.Is(err, turncollab.ErrPermissionDenied):
		return pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
	case errors.Is(err, turncollab.ErrNotFound), errors.Is(err, wt.ErrWorktreeMissing), errors.Is(err, wt.ErrBaseMissing):
		return pluginapi.NewError(pluginapi.CodeNotFound, err.Error())
	case errors.Is(err, turncollab.ErrUnsupported), errors.Is(err, wt.ErrGitTooOldForMergeTree):
		return pluginapi.NewError(pluginapi.CodeUnsupported, err.Error())
	case errors.Is(err, turncollab.ErrBusy), errors.Is(err, wt.ErrSessionRunning), errors.Is(err, wt.ErrMainRepoBusy):
		return pluginapi.NewError(pluginapi.CodeBusy, err.Error())
	case errors.Is(err, turncollab.ErrRetryableQuota):
		return pluginapi.NewRetryableError(pluginapi.CodeQuotaExceeded, err.Error(), 2000)
	case errors.Is(err, turncollab.ErrQuotaExceeded):
		return pluginapi.NewError(pluginapi.CodeQuotaExceeded, err.Error())
	default:
		return capimpl.MapErr(ctx, err)
	}
}
