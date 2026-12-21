// worktree_collab_ops.go 注册并实现受管工作树（workspace.worktree）网关动作路由、owned 范围隔离与工作树错误码映射。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

func registerWorktreeCollabHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	registerAudited(r, deps, pluginapi.CapWorktree, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleWorktreeAction(ctx, deps, req)
	})
}

func invokeWorktreeOp[Req any, Resp any](ctx context.Context, raw json.RawMessage, fn func(context.Context, Req) (Resp, error)) (json.RawMessage, error) {
	var in Req
	if err := capimpl.DecodePayload(raw, &in); err != nil {
		return nil, err
	}
	res, err := fn(ctx, in)
	if err != nil {
		return nil, mapWorktreeCollabErr(ctx, err)
	}
	return capimpl.MarshalJSON(res)
}

func resolveWorktreeSID(explicit, fallback, action string) (string, error) {
	sid := pickFirst(explicit, fallback)
	if !capimpl.IsSafeID(sid) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("workspace.worktree %s requires valid sessionId", action))
	}
	return sid, nil
}

func handleWorktreeAction(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	ops := deps.WorktreeOps
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "workspace.worktree capability is not configured")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	ownedScope := capgate.CapabilityScope(req.Caller, pluginapi.CapWorktree) == "owned"
	if ownedScope && action != pluginapi.WorktreeActionStatus && action != pluginapi.WorktreeActionList && action != pluginapi.WorktreeActionRemove {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("workspace.worktree action %q denied under owned scope", req.Action))
	}
	switch action {
	case pluginapi.WorktreeActionStatus:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error) {
			in.SessionID, in.ProjectID = strings.TrimSpace(in.SessionID), strings.TrimSpace(in.ProjectID)
			if in.SessionID == "" && in.ProjectID == "" {
				in.SessionID = strings.TrimSpace(req.SessionID)
			}
			if in.SessionID != "" && !capimpl.IsSafeID(in.SessionID) {
				return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId")
			}
			if in.ProjectID != "" && !capimpl.IsSafeID(in.ProjectID) {
				return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid projectId")
			}
			if ownedScope {
				if in.SessionID == "" {
					return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "workspace.worktree status requires owned sessionId")
				}
				if err := requireOwnedSessionByStore(c, deps.Store, req.Caller, in.SessionID); err != nil {
					return pluginapi.WorktreeStatusResponse{}, err
				}
			}
			return ops.Status(c, in)
		})
	case pluginapi.WorktreeActionList:
		if !ownedScope {
			return invokeWorktreeOp(ctx, req.Payload, ops.List)
		}
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error) {
			res, err := ops.List(c, in)
			if err != nil {
				return res, err
			}
			return filterOwnedWorktreeList(c, deps.Store, req.Caller, res), nil
		})
	case pluginapi.WorktreeActionGetConfig:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, _ pluginapi.WorktreeGetConfigRequest) (pluginapi.WorktreeConfigResponse, error) {
			return ops.GetConfig(c)
		})
	case pluginapi.WorktreeActionSaveConfig:
		return invokeWorktreeOp(ctx, req.Payload, ops.SaveConfig)
	case pluginapi.WorktreeActionSetProjectPick:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error) {
			if in.ProjectID = strings.TrimSpace(in.ProjectID); !capimpl.IsSafeID(in.ProjectID) {
				return pluginapi.WorktreeSetProjectPickResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree set_project_pick requires valid projectId")
			}
			return ops.SetProjectPick(c, in)
		})
	case pluginapi.WorktreeActionSync:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "sync"); err != nil {
				return pluginapi.WorktreeSyncResponse{}, err
			}
			return ops.Sync(c, in)
		})
	case pluginapi.WorktreeActionMerge:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "merge"); err != nil {
				return pluginapi.WorktreeMergeResponse{}, err
			}
			return ops.Merge(c, in)
		})
	case pluginapi.WorktreeActionRemove:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "remove"); err != nil {
				return pluginapi.WorktreeRemoveResponse{}, err
			}
			if ownedScope {
				if err := requireOwnedSessionByStore(c, deps.Store, req.Caller, in.SessionID); err != nil {
					return pluginapi.WorktreeRemoveResponse{}, err
				}
			}
			return ops.Remove(c, in)
		})
	case pluginapi.WorktreeActionClean:
		return invokeWorktreeOp(ctx, req.Payload, ops.Clean)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown workspace.worktree action %q", req.Action))
	}
}

func mapWorktreeCollabErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, wt.ErrWorktreeMissing), errors.Is(err, wt.ErrBaseMissing):
		return pluginapi.NewError(pluginapi.CodeNotFound, err.Error())
	case errors.Is(err, wt.ErrSessionRunning), errors.Is(err, wt.ErrMainRepoBusy):
		return pluginapi.NewError(pluginapi.CodeBusy, err.Error())
	case errors.Is(err, wt.ErrGitTooOldForMergeTree):
		return pluginapi.NewError(pluginapi.CodeUnsupported, err.Error())
	default:
		return capimpl.MapErr(ctx, err)
	}
}
