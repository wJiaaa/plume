// clients_collab_subsessions.go 定义父子会话任务调度（sessions.subsession）的 Go SDK 类型化客户端
// （SubsessionsClient）及 Host/ToolRun 快捷入口。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Subsessions 返回绑定到当前 Host 的父子会话与协作任务调度客户端（sessions.subsession）。
func (h *Host) Subsessions() *SubsessionsClient { return &SubsessionsClient{host: h} }

// Subsessions 返回绑定当次工具调用上下文的父子会话与协作任务调度客户端（sessions.subsession）。
func (r ToolRun) Subsessions() *SubsessionsClient {
	return &SubsessionsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// SubsessionsClient 封装原子会话派生、子会话启动/等待/汇报、任务账本读写取消与角色工具列表能力（sessions.subsession）。
type SubsessionsClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *SubsessionsClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapSessionsSubsession, action, c.callID, c.sessionID, req, dst)
}

// Launch 原子创建并可选启动子会话或关联顶层会话（sessions.subsession/launch）。
func (c *SubsessionsClient) Launch(ctx context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error) {
	if req.ForkUpToSeq < 0 {
		return pluginapi.SubsessionLaunchResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession launch requires non-negative forkUpToSeq",
		)
	}
	if req.StartTurn && strings.TrimSpace(req.Prompt) == "" {
		return pluginapi.SubsessionLaunchResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession launch with startTurn requires non-empty prompt",
		)
	}
	var out pluginapi.SubsessionLaunchResponse
	return out, c.call(ctx, pluginapi.SubsessionActionLaunch, req, &out)
}

// Start 向目标子会话派发首轮或续跑提示词（sessions.subsession/start）。
func (c *SubsessionsClient) Start(ctx context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession start requires non-empty sessionId",
		)
	}
	if !req.IsContinue && strings.TrimSpace(req.Prompt) == "" {
		return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession start requires non-empty prompt",
		)
	}
	var out pluginapi.SubsessionStartResponse
	return out, c.call(ctx, pluginapi.SubsessionActionStart, req, &out)
}

// Wait 阻塞等待指定子会话或协作任务到达终态或超时返回（sessions.subsession/wait）。
func (c *SubsessionsClient) Wait(ctx context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" && strings.TrimSpace(req.TaskID) == "" {
		return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession wait requires non-empty sessionId or taskId",
		)
	}
	if req.TimeoutMs < 0 {
		return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession wait requires non-negative timeoutMs",
		)
	}
	var out pluginapi.SubsessionWaitResponse
	return out, c.call(ctx, pluginapi.SubsessionActionWait, req, &out)
}

// Report 读取指定子会话或协作任务的汇报摘要与最新输出（sessions.subsession/report）。
func (c *SubsessionsClient) Report(ctx context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" && strings.TrimSpace(req.TaskID) == "" {
		return pluginapi.SubsessionReportResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession report requires non-empty sessionId or taskId",
		)
	}
	var out pluginapi.SubsessionReportResponse
	return out, c.call(ctx, pluginapi.SubsessionActionReport, req, &out)
}

// RegisterTask 向宿主协作任务中心登记新任务（sessions.subsession/register_task，允许 ChildSessionID 为空）。
func (c *SubsessionsClient) RegisterTask(ctx context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
	if strings.TrimSpace(req.Task.ID) == "" {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession register_task requires non-empty task.id",
		)
	}
	if strings.TrimSpace(req.Task.ParentSessionID) == "" {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession register_task requires non-empty task.parentSessionId",
		)
	}
	if req.Task.State != "" && !pluginapi.ValidCollabTaskState(req.Task.State) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession register_task has invalid task.state",
		)
	}
	if req.Task.Origin != "" && !pluginapi.ValidCollabTaskOrigin(req.Task.Origin) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession register_task has invalid task.origin",
		)
	}
	var out pluginapi.SubsessionRegisterTaskResponse
	return out, c.call(ctx, pluginapi.SubsessionActionRegisterTask, req, &out)
}

// UpdateTask 增量更新已登记协作任务的状态、活动日志或终态产物（sessions.subsession/update_task）。
func (c *SubsessionsClient) UpdateTask(ctx context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error) {
	if strings.TrimSpace(req.TaskID) == "" {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession update_task requires non-empty taskId",
		)
	}
	if req.State != "" && !pluginapi.ValidCollabTaskState(req.State) {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession update_task has invalid state",
		)
	}
	var out pluginapi.SubsessionUpdateTaskResponse
	return out, c.call(ctx, pluginapi.SubsessionActionUpdateTask, req, &out)
}

// GetTask 按任务 ID、子会话 ID、工具调用 ID 或解析关键词查询单条协作任务快照（sessions.subsession/get_task）。
func (c *SubsessionsClient) GetTask(ctx context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error) {
	hasKey := strings.TrimSpace(req.TaskID) != "" ||
		strings.TrimSpace(req.ChildSessionID) != "" ||
		strings.TrimSpace(req.ToolCallID) != "" ||
		strings.TrimSpace(req.Query) != ""
	if !hasKey {
		return pluginapi.SubsessionGetTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession get_task requires taskId, childSessionId, toolCallId, or query",
		)
	}
	var out pluginapi.SubsessionGetTaskResponse
	return out, c.call(ctx, pluginapi.SubsessionActionGetTask, req, &out)
}

// ListTasks 按父会话、归属方、来源或状态筛选协作任务列表（sessions.subsession/list_tasks）。
func (c *SubsessionsClient) ListTasks(ctx context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error) {
	if req.State != "" && !pluginapi.ValidCollabTaskState(req.State) {
		return pluginapi.SubsessionListTasksResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession list_tasks has invalid state",
		)
	}
	if req.Origin != "" && !pluginapi.ValidCollabTaskOrigin(req.Origin) {
		return pluginapi.SubsessionListTasksResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession list_tasks has invalid origin",
		)
	}
	var out pluginapi.SubsessionListTasksResponse
	return out, c.call(ctx, pluginapi.SubsessionActionListTasks, req, &out)
}

// CancelTask 取消指定协作任务或批量取消父会话下全部活跃任务（sessions.subsession/cancel_task）。
func (c *SubsessionsClient) CancelTask(ctx context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error) {
	if !req.CancelAll && strings.TrimSpace(req.TaskID) == "" && strings.TrimSpace(req.ChildSessionID) == "" {
		return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"sessions.subsession cancel_task requires taskId, childSessionId, or cancelAll",
		)
	}
	var out pluginapi.SubsessionCancelTaskResponse
	return out, c.call(ctx, pluginapi.SubsessionActionCancelTask, req, &out)
}

// ListTools 按会话与角色读写/黑白名单约束查询可用子会话工具清单（sessions.subsession/list_tools）。
func (c *SubsessionsClient) ListTools(ctx context.Context, req pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error) {
	var out pluginapi.SubsessionListToolsResponse
	return out, c.call(ctx, pluginapi.SubsessionActionListTools, req, &out)
}
