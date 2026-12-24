// clients_collab_worktree_test.go 验证 WorktreeClient 全部 9 动作、WakeupsClient 全部 5 动作、参数早校验与能力鉴权。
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

func TestWorktreeClientEndToEndAndValidation(t *testing.T) {
	var seenActions []string
	var seenSessionIDs []string

	emptySchema := json.RawMessage(`{"type":"object"}`)
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.worktree", Version: "1.0.0"})
	if err := srv.Tool("wt_probe", emptySchema, func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. 必填 ID 参数早校验，不应向宿主发出任何请求。
		_, err := run.Worktree().SetProjectPick(ctx, pluginapi.WorktreeSetProjectPickRequest{ProjectID: "   ", Enabled: true})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty projectId in SetProjectPick")
		_, err = run.Worktree().Sync(ctx, pluginapi.WorktreeSyncRequest{SessionID: ""})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty sessionId in Sync")
		_, err = run.Worktree().Merge(ctx, pluginapi.WorktreeMergeRequest{SessionID: "  "})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty sessionId in Merge")
		_, err = run.Worktree().Remove(ctx, pluginapi.WorktreeRemoveRequest{SessionID: ""})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty sessionId in Remove")

		var nilWT *pluginsdk.WorktreeClient
		_, err = nilWT.GetConfig(ctx)
		assertPluginErrCode(t, err, pluginapi.CodeProcessExited, "nil WorktreeClient")

		// 2. 依次调用全部 9 个动作（覆盖 ToolRun.Worktree 与 Host.Worktree）。
		st, err := run.Worktree().Status(ctx, pluginapi.WorktreeStatusRequest{SessionID: "sess-1", ProjectID: "proj-1", Refresh: true})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		listed, err := run.Worktree().List(ctx, pluginapi.WorktreeListRequest{Refresh: true})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		cfg, err := run.Host.Worktree().GetConfig(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		savedCfg, err := run.Host.Worktree().SaveConfig(ctx, pluginapi.WorktreeSaveConfigRequest{
			Config: pluginapi.WorktreeConfig{RootDir: "~/wt", FetchFirst: true, AutoClean: true, KeepLimit: 12},
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		pick, err := run.Worktree().SetProjectPick(ctx, pluginapi.WorktreeSetProjectPickRequest{ProjectID: "proj-1", Enabled: true})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		synced, err := run.Worktree().Sync(ctx, pluginapi.WorktreeSyncRequest{SessionID: "sess-1", Abort: false})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		merged, err := run.Host.Worktree().Merge(ctx, pluginapi.WorktreeMergeRequest{SessionID: "sess-1"})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		removed, err := run.Worktree().Remove(ctx, pluginapi.WorktreeRemoveRequest{SessionID: "sess-1", Force: false})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		cleaned, err := run.Host.Worktree().Clean(ctx, pluginapi.WorktreeCleanRequest{IgnoreAutoCleanFlag: true})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, _ := json.Marshal(map[string]any{
			"status":   st,
			"list":     listed,
			"config":   cfg,
			"savedCfg": savedCfg,
			"pick":     pick,
			"sync":     synced,
			"merge":    merged,
			"remove":   removed,
			"clean":    cleaned,
		})
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-1"),
		plugintest.WithCapabilities(pluginapi.CapWorktree),
		plugintest.WithCapabilityHandler(pluginapi.CapWorktree, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenActions = append(seenActions, req.Action)
			seenSessionIDs = append(seenSessionIDs, req.SessionID)
			switch req.Action {
			case pluginapi.WorktreeActionStatus:
				b, _ := json.Marshal(pluginapi.WorktreeStatusResponse{
					SessionID: "sess-1", ProjectID: "proj-1", ProjectPicked: true,
					HasActiveWorktree: true, Branch: "plume/session-sess-1", Base: "main", Exists: true,
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionList:
				b, _ := json.Marshal(pluginapi.WorktreeListResponse{
					Items:           []pluginapi.WorktreeManagedItem{{SessionID: "sess-1", Branch: "plume/session-sess-1", Active: true}},
					Config:          pluginapi.WorktreeConfig{KeepLimit: 15},
					ResolvedRootDir: "/var/tmp/wt",
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionGetConfig:
				b, _ := json.Marshal(pluginapi.WorktreeConfigResponse{
					Config:          pluginapi.WorktreeConfig{KeepLimit: 15},
					ResolvedRootDir: "/var/tmp/wt",
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionSaveConfig:
				var in pluginapi.WorktreeSaveConfigRequest
				if err := json.Unmarshal(req.Payload, &in); err != nil {
					return pluginapi.CapabilityResult{}, err
				}
				b, _ := json.Marshal(pluginapi.WorktreeConfigResponse{Config: in.Config, ResolvedRootDir: "/var/tmp/wt-custom"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionSetProjectPick:
				var in pluginapi.WorktreeSetProjectPickRequest
				if err := json.Unmarshal(req.Payload, &in); err != nil {
					return pluginapi.CapabilityResult{}, err
				}
				b, _ := json.Marshal(pluginapi.WorktreeSetProjectPickResponse{ProjectID: in.ProjectID, Enabled: in.Enabled})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionSync:
				b, _ := json.Marshal(pluginapi.WorktreeSyncResponse{Commits: 2, BaseBranch: "main"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionMerge:
				b, _ := json.Marshal(pluginapi.WorktreeMergeResponse{Commits: 3, MergedCommit: "abc123", Method: "in-place", BaseBranch: "main", SourceBranch: "plume/session-sess-1"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionRemove:
				b, _ := json.Marshal(pluginapi.WorktreeRemoveResponse{OK: true, SessionID: "sess-1", Branch: "plume/session-sess-1"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.WorktreeActionClean:
				b, _ := json.Marshal(pluginapi.WorktreeCleanResponse{CleanedSessionIDs: []string{"sess-old"}, SkippedDirty: 1, SkippedActive: 1})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	res, err := h.CallTool("wt_probe", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool wt_probe failed: %v", err)
	}
	wantActions := []string{
		"status", "list", "get_config", "save_config",
		"set_project_pick", "sync", "merge", "remove", "clean",
	}
	if len(seenActions) != len(wantActions) {
		t.Fatalf("seenActions = %v, want %v", seenActions, wantActions)
	}
	for i, a := range wantActions {
		if seenActions[i] != a {
			t.Fatalf("seenActions[%d] = %q, want %q", i, seenActions[i], a)
		}
		if seenSessionIDs[i] != "sess-1" {
			t.Fatalf("seenSessionIDs[%d] = %q, want sess-1", i, seenSessionIDs[i])
		}
	}

	var decoded struct {
		Status   pluginapi.WorktreeStatusResponse         `json:"status"`
		List     pluginapi.WorktreeListResponse           `json:"list"`
		Config   pluginapi.WorktreeConfigResponse         `json:"config"`
		SavedCfg pluginapi.WorktreeConfigResponse         `json:"savedCfg"`
		Pick     pluginapi.WorktreeSetProjectPickResponse `json:"pick"`
		Sync     pluginapi.WorktreeSyncResponse           `json:"sync"`
		Merge    pluginapi.WorktreeMergeResponse          `json:"merge"`
		Remove   pluginapi.WorktreeRemoveResponse         `json:"remove"`
		Clean    pluginapi.WorktreeCleanResponse          `json:"clean"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if !decoded.Status.HasActiveWorktree || len(decoded.List.Items) != 1 || decoded.Config.Config.KeepLimit != 15 ||
		decoded.SavedCfg.Config.KeepLimit != 12 || !decoded.Pick.Enabled || decoded.Sync.Commits != 2 ||
		decoded.Merge.MergedCommit != "abc123" || !decoded.Remove.OK || len(decoded.Clean.CleanedSessionIDs) != 1 {
		t.Fatalf("unexpected decoded worktree results: %+v", decoded)
	}
}

func TestAlarmsAndNotificationsClientsEndToEnd(t *testing.T) {
	var seenAlarmActions []string
	var seenNotifActions []string

	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.alarms", Version: "1.0.0", API: pluginapi.V2_12Range})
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

func TestWorktreeAlarmsAndNotificationsRequireCapabilityGrant(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.collabdeny", Version: "1.0.0"})
	if err := srv.Tool("try_wt", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Worktree().GetConfig(ctx)
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}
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
	_, err := h.CallTool("try_wt", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "worktree without grant")
	_, err = h.CallTool("try_alarms", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "alarms without grant")
	_, err = h.CallTool("try_notifs", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "notifications without grant")
}
