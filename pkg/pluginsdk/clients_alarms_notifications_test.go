// clients_alarms_notifications_test.go 验证 AlarmsClient 与 NotificationsClient 全部动作、参数早校验与能力鉴权。
package pluginsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func assertPluginErrCode(t *testing.T, err error, want pluginapi.Code, desc ...string) {
	t.Helper()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != want {
		if len(desc) > 0 && desc[0] != "" {
			t.Fatalf("%s: expected error code %q, got %v", desc[0], want, err)
		}
		t.Fatalf("expected plugin error code %q, got %v", want, err)
	}
}

func TestAlarmsAndNotificationsClientsEndToEnd(t *testing.T) {
	var seenAlarmActions []string
	var seenNotifActions []string

	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.alarms", Version: "1.0.0", API: pluginapi.V2_15Range})
	if err := srv.Tool("probe_v28", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. 客户端参数前置校验与 nil 防御（不得触达宿主）。
		_, err := run.Alarms().Get(ctx, " ")
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty id in Alarms.Get")
		_, err = run.Alarms().Clear(ctx, "")
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty id in Alarms.Clear")
		_, err = run.Alarms().Set(ctx, pluginapi.AlarmSpec{ID: "bad", Kind: pluginapi.AlarmKindInterval, IntervalSeconds: 5})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "interval < 60s in Alarms.Set")
		_, err = run.Notifications().Remove(ctx, " ")
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty id in Notifications.Remove")
		_, err = run.Notifications().Upsert(ctx, pluginapi.NotificationSpec{ID: "n1", Title: ""})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty title in Notifications.Upsert")

		var nilAlarms *pluginsdk.AlarmsClient
		_, err = nilAlarms.List(ctx)
		assertPluginErrCode(t, err, pluginapi.CodeProcessExited, "nil AlarmsClient")
		var nilNotifs *pluginsdk.NotificationsClient
		_, err = nilNotifs.List(ctx)
		assertPluginErrCode(t, err, pluginapi.CodeProcessExited, "nil NotificationsClient")

		// 2. 完整 alarms.manage 4 动作。
		setRes, err := run.Alarms().Set(ctx, pluginapi.AlarmSpec{
			ID:            "morning",
			Kind:          pluginapi.AlarmKindDaily,
			DailyTime:     "09:00",
			MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		getRes, err := run.Host.Alarms().Get(ctx, "morning")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		listRes, err := run.Alarms().List(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		clrRes, err := run.Alarms().Clear(ctx, "morning")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		// 3. 完整 ui.notifications 4 动作。
		upRes, err := run.Notifications().Upsert(ctx, pluginapi.NotificationSpec{
			ID:         "alert-1",
			Title:      "检查失败",
			Status:     "失败",
			Tone:       pluginapi.NotificationToneDanger,
			Unread:     true,
			PageSlotID: "scheduled",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		nList, err := run.Host.Notifications().List(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		nRem, err := run.Notifications().Remove(ctx, "alert-1")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		nClr, err := run.Host.Notifications().Clear(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, _ := json.Marshal(map[string]any{
			"set":   setRes,
			"get":   getRes,
			"list":  listRes,
			"clear": clrRes,
			"up":    upRes,
			"nList": nList,
			"nRem":  nRem,
			"nClr":  nClr,
		})
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	sampleAlarm := pluginapi.AlarmRecord{
		AlarmSpec:       pluginapi.AlarmSpec{ID: "morning", Kind: pluginapi.AlarmKindDaily, DailyTime: "09:00", MisfirePolicy: pluginapi.AlarmMisfireFireOnce},
		NextRunAtUnixMs: 1700086400000,
	}
	sampleNotif := pluginapi.NotificationSpec{
		ID: "alert-1", Title: "检查失败", Status: "失败", Tone: pluginapi.NotificationToneDanger, Unread: true, PageSlotID: "scheduled",
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-2"),
		plugintest.WithCapabilities(pluginapi.CapAlarmsManage, pluginapi.CapUINotifications),
		plugintest.WithCapabilityHandler(pluginapi.CapAlarmsManage, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenAlarmActions = append(seenAlarmActions, req.Action)
			switch req.Action {
			case pluginapi.AlarmActionSet:
				b, _ := json.Marshal(pluginapi.AlarmSetResponse{Alarm: sampleAlarm, ServerNowUnixMs: 1700000000000})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.AlarmActionGet:
				b, _ := json.Marshal(pluginapi.AlarmGetResponse{Found: true, Alarm: &sampleAlarm, ServerNowUnixMs: 1700000000000})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.AlarmActionList:
				b, _ := json.Marshal(pluginapi.AlarmListResponse{Alarms: []pluginapi.AlarmRecord{sampleAlarm}, ServerNowUnixMs: 1700000000000})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.AlarmActionClear:
				b, _ := json.Marshal(pluginapi.AlarmClearResponse{OK: true, Removed: 1})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapUINotifications, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenNotifActions = append(seenNotifActions, req.Action)
			switch req.Action {
			case pluginapi.NotificationActionUpsert:
				b, _ := json.Marshal(pluginapi.NotificationUpsertResponse{Notification: sampleNotif})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.NotificationActionList:
				b, _ := json.Marshal(pluginapi.NotificationListResponse{Notifications: []pluginapi.NotificationSpec{sampleNotif}})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.NotificationActionRemove:
				b, _ := json.Marshal(pluginapi.NotificationRemoveResponse{OK: true, Removed: 1})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.NotificationActionClear:
				b, _ := json.Marshal(pluginapi.NotificationClearResponse{OK: true, Removed: 0})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	res, err := h.CallTool("probe_v28", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool probe_v28 failed: %v", err)
	}
	if len(seenAlarmActions) != 4 || seenAlarmActions[0] != "set" || seenAlarmActions[3] != "clear" {
		t.Fatalf("unexpected alarm actions: %v", seenAlarmActions)
	}
	if len(seenNotifActions) != 4 || seenNotifActions[0] != "upsert" || seenNotifActions[3] != "clear" {
		t.Fatalf("unexpected notif actions: %v", seenNotifActions)
	}
	var decoded struct {
		Set   pluginapi.AlarmSetResponse           `json:"set"`
		Get   pluginapi.AlarmGetResponse           `json:"get"`
		List  pluginapi.AlarmListResponse          `json:"list"`
		Clear pluginapi.AlarmClearResponse         `json:"clear"`
		Up    pluginapi.NotificationUpsertResponse `json:"up"`
		NList pluginapi.NotificationListResponse   `json:"nList"`
		NRem  pluginapi.NotificationRemoveResponse `json:"nRem"`
		NClr  pluginapi.NotificationClearResponse  `json:"nClr"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if decoded.Set.Alarm.ID != "morning" || !decoded.Get.Found || len(decoded.List.Alarms) != 1 || !decoded.Clear.OK ||
		decoded.Up.Notification.ID != "alert-1" || len(decoded.NList.Notifications) != 1 || !decoded.NRem.OK || !decoded.NClr.OK {
		t.Fatalf("unexpected decoded v2.8 results: %+v", decoded)
	}
}

func TestAlarmsAndNotificationsRequireCapabilityGrant(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.collabdeny", Version: "1.0.0"})
	if err := srv.Tool("try_alarms", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Alarms().List(ctx)
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}
	if err := srv.Tool("try_notifs", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Notifications().List(ctx)
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	h := plugintest.New(t, srv)
	_, err := h.CallTool("try_alarms", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "alarms without grant")
	_, err = h.CallTool("try_notifs", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "notifications without grant")
}
