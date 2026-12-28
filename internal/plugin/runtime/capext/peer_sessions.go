// peer_sessions.go 实现同伴会话互通能力（sessions.peer）的纯协议门面，
// 所有 8 个读写与治理动作全部经窄接口 PeerSessionOps 委托至唯一的 L3 原生协作服务。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// PeerSessionOps 抽象宿主侧 sessions.peer 能力网关的全部 8 个强类型同伴会话读写与治理动作。
type PeerSessionOps interface {
	List(ctx context.Context, callerSessionID string, req pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error)
	Read(ctx context.Context, callerSessionID string, req pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error)
	Send(ctx context.Context, callerSessionID, callerPluginID string, req pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error)
	Receipts(ctx context.Context, callerSessionID string, req pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error)
	Stats(ctx context.Context) (pluginapi.PeerStatsResponse, error)
	Search(ctx context.Context, callerSessionID string, req pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error)
	Stop(ctx context.Context, callerSessionID string, req pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error)
	Detach(ctx context.Context, callerSessionID string, req pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error)
}

type peerSessionHandler struct {
	deps Deps
}

func registerPeerSessionHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	h := &peerSessionHandler{deps: deps}
	registerAudited(r, deps, pluginapi.CapSessionPeer, h.handlePeer)
}

func (h *peerSessionHandler) handlePeer(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	ops := h.deps.PeerSessionOps
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "peer session operations are not configured")
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case pluginapi.PeerActionList:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error) {
			return ops.List(c, req.SessionID, in)
		})
	case pluginapi.PeerActionRead:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error) {
			return ops.Read(c, req.SessionID, in)
		})
	case pluginapi.PeerActionSend:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error) {
			return ops.Send(c, req.SessionID, req.Caller.PluginID, in)
		})
	case pluginapi.PeerActionReceipts:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error) {
			return ops.Receipts(c, req.SessionID, in)
		})
	case pluginapi.PeerActionStats:
		res, err := ops.Stats(ctx)
		if err != nil {
			return nil, mapWorktreeCollabErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case pluginapi.PeerActionSearch:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error) {
			return ops.Search(c, req.SessionID, in)
		})
	case pluginapi.PeerActionStop:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error) {
			return ops.Stop(c, req.SessionID, in)
		})
	case pluginapi.PeerActionDetach:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error) {
			return ops.Detach(c, req.SessionID, in)
		})
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown sessions.peer action %q", req.Action))
	}
}
