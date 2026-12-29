// clients_alarms_notifications.go 定义通用闹钟（alarms.manage）与通用通知中心（ui.notifications）的 Go SDK 类型化客户端。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Alarms 返回绑定到当前 Host 的通用闹钟能力客户端（alarms.manage）。
func (h *Host) Alarms() *AlarmsClient { return &AlarmsClient{host: h} }

// Notifications 返回绑定到当前 Host 的通用顶栏通知中心能力客户端（ui.notifications）。
func (h *Host) Notifications() *NotificationsClient { return &NotificationsClient{host: h} }

// Alarms 返回绑定当次工具调用上下文的通用闹钟能力客户端（alarms.manage）。
func (r ToolRun) Alarms() *AlarmsClient {
	return &AlarmsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Notifications 返回绑定当次工具调用上下文的通用通知中心能力客户端（ui.notifications）。
func (r ToolRun) Notifications() *NotificationsClient {
	return &NotificationsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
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
