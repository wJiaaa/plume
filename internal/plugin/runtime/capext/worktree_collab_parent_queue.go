// worktree_collab_parent_queue.go 定义父会话队列能力网关（parent.enqueue）的窄协议接口与工作树/协作通用编解码及错误映射。
package capext

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// ParentDeliverModeSendNow 表示立刻中断/发出父会话中已排队的指定条目（走 SendQueueItemNow）。
	ParentDeliverModeSendNow = "send_now"
	// ParentDeliverModeTransferToChild 表示将父会话排队项（含完整附件与文件引用）原子转发到侧聊子会话并在受理后清除源项。
	ParentDeliverModeTransferToChild = "transfer_to_child"
)

// ParentQueueOps 抽象宿主侧 parent.enqueue 能力网关的全部 5 个父队列投递与管理动作。
type ParentQueueOps interface {
	Enqueue(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Send(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Steer(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Clear(ctx context.Context, req pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error)
	List(ctx context.Context, req pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error)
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
