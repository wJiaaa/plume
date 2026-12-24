// clients_peer.go 定义同伴会话互通能力（sessions.peer）的类型化客户端 PeerSessionsClient。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// PeerSessionsClient 封装遵循统一谱系可见性规则的同伴会话互通能力（sessions.peer）。
type PeerSessionsClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *PeerSessionsClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapSessionPeer, action, c.callID, c.sessionID, req, dst)
}

// List 分页列举当前会话可见的同伴会话及自身谱系上下文（sessions.peer/list）。
func (c *PeerSessionsClient) List(ctx context.Context, req pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error) {
	var out pluginapi.PeerListResponse
	return out, c.call(ctx, pluginapi.PeerActionList, req, &out)
}

// Read 无打扰分页只读目标可见同伴会话的消息记录（sessions.peer/read）。
func (c *PeerSessionsClient) Read(ctx context.Context, req pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error) {
	if strings.TrimSpace(req.To) == "" {
		return pluginapi.PeerReadResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer read requires non-empty to")
	}
	var out pluginapi.PeerReadResponse
	return out, c.call(ctx, pluginapi.PeerActionRead, req, &out)
}

// Send 向目标可见同伴会话投递单向来信并立即返回投递回执（sessions.peer/send）。
func (c *PeerSessionsClient) Send(ctx context.Context, req pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error) {
	if strings.TrimSpace(req.To) == "" || strings.TrimSpace(req.Message) == "" {
		return pluginapi.PeerSendResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer send requires non-empty to and message")
	}
	var out pluginapi.PeerSendResponse
	return out, c.call(ctx, pluginapi.PeerActionSend, req, &out)
}

// Receipts 查询指定会话或来信 ID 集合的跨会话投递回执快照（sessions.peer/receipts）。
func (c *PeerSessionsClient) Receipts(ctx context.Context, req pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error) {
	var out pluginapi.PeerReceiptsResponse
	return out, c.call(ctx, pluginapi.PeerActionReceipts, req, &out)
}

// Stats 查询脱敏聚合后的全仓回执状态统计与定向限流对计数（sessions.peer/stats）。
func (c *PeerSessionsClient) Stats(ctx context.Context) (pluginapi.PeerStatsResponse, error) {
	var out pluginapi.PeerStatsResponse
	return out, c.call(ctx, pluginapi.PeerActionStats, struct{}{}, &out)
}

// Detach 将独立工作树派生会话从直属源会话解绑，保留 forkedFrom 历史记录（sessions.peer/detach）。
func (c *PeerSessionsClient) Detach(ctx context.Context, req pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error) {
	if strings.TrimSpace(req.To) == "" {
		return pluginapi.PeerDetachResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer detach requires non-empty to")
	}
	var out pluginapi.PeerDetachResponse
	return out, c.call(ctx, pluginapi.PeerActionDetach, req, &out)
}

// Search 在当前会话可见同伴会话集合内按关键词检索历史消息摘要（sessions.peer/search）。
func (c *PeerSessionsClient) Search(ctx context.Context, req pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error) {
	if strings.TrimSpace(req.Query) == "" {
		return pluginapi.PeerSearchResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer search requires non-empty query")
	}
	var out pluginapi.PeerSearchResponse
	return out, c.call(ctx, pluginapi.PeerActionSearch, req, &out)
}

// Stop 由直属源会话请求停止正在运行且未卡审批的派生会话当前轮次（sessions.peer/stop）。
func (c *PeerSessionsClient) Stop(ctx context.Context, req pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error) {
	if strings.TrimSpace(req.To) == "" {
		return pluginapi.PeerStopResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer stop requires non-empty to")
	}
	var out pluginapi.PeerStopResponse
	return out, c.call(ctx, pluginapi.PeerActionStop, req, &out)
}
