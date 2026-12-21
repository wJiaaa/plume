// clients_collab_worktree.go 定义受管工作树（workspace.worktree）、通用闹钟（alarms.manage）与通用通知中心（ui.notifications）的 Go SDK 类型化客户端。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Worktree 返回绑定到当前 Host 的受管工作树能力客户端（workspace.worktree）。
func (h *Host) Worktree() *WorktreeClient { return &WorktreeClient{host: h} }

// Alarms 返回绑定到当前 Host 的通用闹钟能力客户端（alarms.manage）。
func (h *Host) Alarms() *AlarmsClient { return &AlarmsClient{host: h} }

// Notifications 返回绑定到当前 Host 的通用顶栏通知中心能力客户端（ui.notifications）。
func (h *Host) Notifications() *NotificationsClient { return &NotificationsClient{host: h} }

// Worktree 返回绑定当次工具调用上下文的受管工作树能力客户端（workspace.worktree）。
func (r ToolRun) Worktree() *WorktreeClient {
	return &WorktreeClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Alarms 返回绑定当次工具调用上下文的通用闹钟能力客户端（alarms.manage）。
func (r ToolRun) Alarms() *AlarmsClient {
	return &AlarmsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Notifications 返回绑定当次工具调用上下文的通用通知中心能力客户端（ui.notifications）。
func (r ToolRun) Notifications() *NotificationsClient {
	return &NotificationsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// WorktreeClient 封装受管 Git 工作树的状态查询、配置读写、项目勾选、同步、合并、移除与清理能力（workspace.worktree）。
type WorktreeClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *WorktreeClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapWorktree, action, c.callID, c.sessionID, req, dst)
}

// Status 查询指定会话或项目的工作树映射记录、项目勾选态与实时 Git 探测状态（workspace.worktree/status）。
func (c *WorktreeClient) Status(ctx context.Context, req pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error) {
	var out pluginapi.WorktreeStatusResponse
	return out, c.call(ctx, pluginapi.WorktreeActionStatus, req, &out)
}

// List 列举全部受管工作树清单、当前全局配置与宿主机解析后存放根目录（workspace.worktree/list）。
func (c *WorktreeClient) List(ctx context.Context, req pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error) {
	var out pluginapi.WorktreeListResponse
	return out, c.call(ctx, pluginapi.WorktreeActionList, req, &out)
}

// GetConfig 读取受管工作树全局配置与解析后的存放根目录（workspace.worktree/get_config）。
func (c *WorktreeClient) GetConfig(ctx context.Context) (pluginapi.WorktreeConfigResponse, error) {
	var out pluginapi.WorktreeConfigResponse
	return out, c.call(ctx, pluginapi.WorktreeActionGetConfig, pluginapi.WorktreeGetConfigRequest{}, &out)
}

// SaveConfig 保存并规范化受管工作树全局配置（workspace.worktree/save_config）。
func (c *WorktreeClient) SaveConfig(ctx context.Context, req pluginapi.WorktreeSaveConfigRequest) (pluginapi.WorktreeConfigResponse, error) {
	var out pluginapi.WorktreeConfigResponse
	return out, c.call(ctx, pluginapi.WorktreeActionSaveConfig, req, &out)
}

// SetProjectPick 设置指定项目在新会话创建时的独立工作树勾选状态（workspace.worktree/set_project_pick）。
func (c *WorktreeClient) SetProjectPick(ctx context.Context, req pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error) {
	if strings.TrimSpace(req.ProjectID) == "" {
		return pluginapi.WorktreeSetProjectPickResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree set_project_pick requires non-empty projectId")
	}
	var out pluginapi.WorktreeSetProjectPickResponse
	return out, c.call(ctx, pluginapi.WorktreeActionSetProjectPick, req, &out)
}

// Sync 将基分支最新提交同步至目标会话工作树，或在 Abort 为 true 时中止未完成的同步冲突（workspace.worktree/sync）。
func (c *WorktreeClient) Sync(ctx context.Context, req pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return pluginapi.WorktreeSyncResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree sync requires non-empty sessionId")
	}
	var out pluginapi.WorktreeSyncResponse
	return out, c.call(ctx, pluginapi.WorktreeActionSync, req, &out)
}

// Merge 将指定会话的工作树分支合并回其基分支（workspace.worktree/merge）。
func (c *WorktreeClient) Merge(ctx context.Context, req pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return pluginapi.WorktreeMergeResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree merge requires non-empty sessionId")
	}
	var out pluginapi.WorktreeMergeResponse
	return out, c.call(ctx, pluginapi.WorktreeActionMerge, req, &out)
}

// Remove 安全移除、强制移除指定会话的工作树，或在 ClearErrorOnly 为 true 时仅清理建树失败记录（workspace.worktree/remove）。
func (c *WorktreeClient) Remove(ctx context.Context, req pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return pluginapi.WorktreeRemoveResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree remove requires non-empty sessionId")
	}
	var out pluginapi.WorktreeRemoveResponse
	return out, c.call(ctx, pluginapi.WorktreeActionRemove, req, &out)
}

// Clean 按配置或强制触发清理闲置且干净的受管工作树目录（workspace.worktree/clean）。
func (c *WorktreeClient) Clean(ctx context.Context, req pluginapi.WorktreeCleanRequest) (pluginapi.WorktreeCleanResponse, error) {
	var out pluginapi.WorktreeCleanResponse
	return out, c.call(ctx, pluginapi.WorktreeActionClean, req, &out)
}

// AlarmsClient 封装宿主通用闹钟能力的注册、查询、列举与清理操作（alarms.manage）。
type AlarmsClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *AlarmsClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapAlarmsManage, action, c.callID, c.sessionID, req, dst)
}

// Set 创建或覆写一条持久化通用闹钟（alarms.manage/set）。
func (c *AlarmsClient) Set(ctx context.Context, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error) {
	if err := pluginapi.ValidateAlarmSpec(&spec); err != nil {
		return pluginapi.AlarmSetResponse{}, err
	}
	var out pluginapi.AlarmSetResponse
	return out, c.call(ctx, pluginapi.AlarmActionSet, pluginapi.AlarmSetRequest{Alarm: spec}, &out)
}

// Get 按闹钟 ID 查询当前插件的单条闹钟记录（alarms.manage/get）。
func (c *AlarmsClient) Get(ctx context.Context, id string) (pluginapi.AlarmGetResponse, error) {
	if strings.TrimSpace(id) == "" {
		return pluginapi.AlarmGetResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "alarms.manage get requires non-empty id")
	}
	var out pluginapi.AlarmGetResponse
	return out, c.call(ctx, pluginapi.AlarmActionGet, pluginapi.AlarmGetRequest{ID: strings.TrimSpace(id)}, &out)
}

// List 列举当前插件登记的全部通用闹钟与宿主时钟（alarms.manage/list）。
func (c *AlarmsClient) List(ctx context.Context) (pluginapi.AlarmListResponse, error) {
	var out pluginapi.AlarmListResponse
	return out, c.call(ctx, pluginapi.AlarmActionList, pluginapi.AlarmListRequest{}, &out)
}

// Clear 删除指定 ID 的闹钟（alarms.manage/clear）。
func (c *AlarmsClient) Clear(ctx context.Context, id string) (pluginapi.AlarmClearResponse, error) {
	if strings.TrimSpace(id) == "" {
		return pluginapi.AlarmClearResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "alarms.manage clear requires non-empty id")
	}
	var out pluginapi.AlarmClearResponse
	return out, c.call(ctx, pluginapi.AlarmActionClear, pluginapi.AlarmClearRequest{ID: strings.TrimSpace(id)}, &out)
}

// ClearAll 清空当前插件登记的全部通用闹钟（alarms.manage/clear all=true）。
func (c *AlarmsClient) ClearAll(ctx context.Context) (pluginapi.AlarmClearResponse, error) {
	var out pluginapi.AlarmClearResponse
	return out, c.call(ctx, pluginapi.AlarmActionClear, pluginapi.AlarmClearRequest{All: true}, &out)
}

// NotificationsClient 封装宿主顶栏通知中心通用持久化通知的写入、移除、列举与清空操作（ui.notifications）。
type NotificationsClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *NotificationsClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapUINotifications, action, c.callID, c.sessionID, req, dst)
}

// Upsert 创建或更新一条顶栏持久通知（ui.notifications/upsert）。
func (c *NotificationsClient) Upsert(ctx context.Context, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error) {
	if err := pluginapi.ValidateNotificationSpec(&spec); err != nil {
		return pluginapi.NotificationUpsertResponse{}, err
	}
	var out pluginapi.NotificationUpsertResponse
	return out, c.call(ctx, pluginapi.NotificationActionUpsert, pluginapi.NotificationUpsertRequest{Notification: spec}, &out)
}

// Remove 按 ID 删除一条顶栏通知（ui.notifications/remove）。
func (c *NotificationsClient) Remove(ctx context.Context, id string) (pluginapi.NotificationRemoveResponse, error) {
	if strings.TrimSpace(id) == "" {
		return pluginapi.NotificationRemoveResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui.notifications remove requires non-empty id")
	}
	var out pluginapi.NotificationRemoveResponse
	return out, c.call(ctx, pluginapi.NotificationActionRemove, pluginapi.NotificationRemoveRequest{ID: strings.TrimSpace(id)}, &out)
}

// List 列举当前插件发布的全部顶栏通知（ui.notifications/list）。
func (c *NotificationsClient) List(ctx context.Context) (pluginapi.NotificationListResponse, error) {
	var out pluginapi.NotificationListResponse
	return out, c.call(ctx, pluginapi.NotificationActionList, pluginapi.NotificationListRequest{}, &out)
}

// Clear 清空当前插件发布的全部顶栏通知（ui.notifications/clear）。
func (c *NotificationsClient) Clear(ctx context.Context) (pluginapi.NotificationClearResponse, error) {
	var out pluginapi.NotificationClearResponse
	return out, c.call(ctx, pluginapi.NotificationActionClear, pluginapi.NotificationClearRequest{}, &out)
}
