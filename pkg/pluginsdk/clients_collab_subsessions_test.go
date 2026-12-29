// clients_collab_subsessions_test.go 验证 SubsessionsClient 全部 10 动作、参数早校验、能力鉴权，
// 以及只读上下文查询客户端（Projects / Model.List / Permissions）与 DataDir 握手访问。
package pluginsdk_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestSubsessionsClientEndToEndAndValidation(t *testing.T) {
	var seenActions []string
	var seenSessionIDs []string

	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.subsess", Version: "1.0.0"})
	if err := srv.Tool("sub_probe", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. 必填参数与枚举早校验（不得发出任何宿主请求）。
		_, err := run.Subsessions().Launch(ctx, pluginapi.SubsessionLaunchRequest{ForkUpToSeq: -1})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "negative forkUpToSeq in Launch")
		_, err = run.Subsessions().Launch(ctx, pluginapi.SubsessionLaunchRequest{StartTurn: true, Prompt: "  "})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "startTurn without prompt in Launch")
		_, err = run.Subsessions().Start(ctx, pluginapi.SubsessionStartRequest{SessionID: "", Prompt: "go"})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty sessionId in Start")
		_, err = run.Subsessions().Start(ctx, pluginapi.SubsessionStartRequest{SessionID: "c1", Prompt: "  "})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty prompt in Start")
		_, err = run.Subsessions().Wait(ctx, pluginapi.SubsessionWaitRequest{})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty target in Wait")
		_, err = run.Subsessions().Wait(ctx, pluginapi.SubsessionWaitRequest{TaskID: "t1", TimeoutMs: -5})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "negative timeoutMs in Wait")
		_, err = run.Subsessions().Report(ctx, pluginapi.SubsessionReportRequest{})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty target in Report")
		_, err = run.Subsessions().RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
			Task: pluginapi.CollabTaskSnapshot{ParentSessionID: "p1"},
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty task.id in RegisterTask")
		_, err = run.Subsessions().RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
			Task: pluginapi.CollabTaskSnapshot{ID: "t1"},
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty parentSessionId in RegisterTask")
		_, err = run.Subsessions().RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
			Task: pluginapi.CollabTaskSnapshot{ID: "t1", ParentSessionID: "p1", State: "bogus"},
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "invalid state in RegisterTask")
		_, err = run.Subsessions().RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
			Task: pluginapi.CollabTaskSnapshot{ID: "t1", ParentSessionID: "p1", Origin: "bogus"},
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "invalid origin in RegisterTask")
		_, err = run.Subsessions().UpdateTask(ctx, pluginapi.SubsessionUpdateTaskRequest{TaskID: "  "})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty taskId in UpdateTask")
		_, err = run.Subsessions().UpdateTask(ctx, pluginapi.SubsessionUpdateTaskRequest{TaskID: "t1", State: "bogus"})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "invalid state in UpdateTask")
		_, err = run.Subsessions().GetTask(ctx, pluginapi.SubsessionGetTaskRequest{})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty keys in GetTask")
		_, err = run.Subsessions().ListTasks(ctx, pluginapi.SubsessionListTasksRequest{State: "bogus"})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "invalid state in ListTasks")
		_, err = run.Subsessions().ListTasks(ctx, pluginapi.SubsessionListTasksRequest{Origin: "bogus"})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "invalid origin in ListTasks")
		_, err = run.Subsessions().CancelTask(ctx, pluginapi.SubsessionCancelTaskRequest{})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty target in CancelTask")

		var nilSub *pluginsdk.SubsessionsClient
		_, err = nilSub.ListTools(ctx, pluginapi.SubsessionListToolsRequest{})
		assertPluginErrCode(t, err, pluginapi.CodeProcessExited, "nil SubsessionsClient")

		// 2. 依次验证全部 10 动作（覆盖 ToolRun.Subsessions 与 Host.Subsessions）。
		launched, err := run.Subsessions().Launch(ctx, pluginapi.SubsessionLaunchRequest{
			ParentSessionID: "p1",
			Owner:           "plume.subagents",
			Kind:            "subagent",
			Title:           "审查员",
			Role:            "reviewer",
			ReadOnly:        true,
			UseWorktree:     true,
			RunWorktreeInit: true,
			ReportBack:      true,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		started, err := run.Subsessions().Start(ctx, pluginapi.SubsessionStartRequest{
			SessionID:  launched.SessionID,
			IsContinue: true,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		waited, err := run.Host.Subsessions().Wait(ctx, pluginapi.SubsessionWaitRequest{
			TaskID:    "ns-native1",
			TimeoutMs: 2500,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		reported, err := run.Subsessions().Report(ctx, pluginapi.SubsessionReportRequest{SessionID: launched.SessionID})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		registered, err := run.Subsessions().RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
			Task: pluginapi.CollabTaskSnapshot{
				ID:              "ns-native1",
				ParentSessionID: "p1",
				ChildSessionID:  "",
				Origin:          pluginapi.CollabTaskOriginProviderNative,
				State:           pluginapi.CollabTaskStateRunning,
				Provider:        "codex",
			},
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		updated, err := run.Host.Subsessions().UpdateTask(ctx, pluginapi.SubsessionUpdateTaskRequest{
			TaskID:         "ns-native1",
			State:          pluginapi.CollabTaskStateDone,
			AppendActivity: []string{"finished checks"},
			MemoryOnly:     true,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		gotTask, err := run.Subsessions().GetTask(ctx, pluginapi.SubsessionGetTaskRequest{
			ParentSessionID: "p1",
			Query:           "ns-native1",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		listedTasks, err := run.Host.Subsessions().ListTasks(ctx, pluginapi.SubsessionListTasksRequest{
			ParentSessionID: "p1",
			Origin:          pluginapi.CollabTaskOriginProviderNative,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		cancelled, err := run.Subsessions().CancelTask(ctx, pluginapi.SubsessionCancelTaskRequest{
			ParentSessionID: "p1",
			CancelAll:       true,
			Reason:          "parent_truncated",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		toolsRes, err := run.Host.Subsessions().ListTools(ctx, pluginapi.SubsessionListToolsRequest{
			SessionID: launched.SessionID,
			ReadOnly:  true,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, _ := json.Marshal(map[string]any{
			"launched":    launched,
			"started":     started,
			"waited":      waited,
			"reported":    reported,
			"registered":  registered,
			"updated":     updated,
			"gotTask":     gotTask,
			"listedTasks": listedTasks,
			"cancelled":   cancelled,
			"tools":       toolsRes,
		})
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	nativeSnap := pluginapi.CollabTaskSnapshot{
		ID:              "ns-native1",
		ParentSessionID: "p1",
		Origin:          pluginapi.CollabTaskOriginProviderNative,
		State:           pluginapi.CollabTaskStateDone,
		Provider:        "codex",
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("p1"),
		plugintest.WithCapabilities(pluginapi.CapSessionsSubsession),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenActions = append(seenActions, req.Action)
			seenSessionIDs = append(seenSessionIDs, req.SessionID)
			switch req.Action {
			case pluginapi.SubsessionActionLaunch:
				b, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK: true, SessionID: "child-9", ParentSessionID: "p1", WorktreeBranch: "plume/child-9",
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionStart:
				b, _ := json.Marshal(pluginapi.SubsessionStartResponse{OK: true, SessionID: "child-9", TurnID: "turn-1"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionWait:
				b, _ := json.Marshal(pluginapi.SubsessionWaitResponse{TaskID: "ns-native1", State: pluginapi.CollabTaskStateDone, Task: &nativeSnap})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionReport:
				b, _ := json.Marshal(pluginapi.SubsessionReportResponse{SessionID: "child-9", State: pluginapi.CollabTaskStateDone, Summary: "ok"})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionRegisterTask:
				b, _ := json.Marshal(pluginapi.SubsessionRegisterTaskResponse{Task: nativeSnap, Version: 1})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionUpdateTask:
				b, _ := json.Marshal(pluginapi.SubsessionUpdateTaskResponse{Task: nativeSnap, Version: 2})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionGetTask:
				b, _ := json.Marshal(pluginapi.SubsessionGetTaskResponse{Found: true, Task: &nativeSnap})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionListTasks:
				b, _ := json.Marshal(pluginapi.SubsessionListTasksResponse{ParentSessionID: "p1", Tasks: []pluginapi.CollabTaskSnapshot{nativeSnap}, Version: 2})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionCancelTask:
				b, _ := json.Marshal(pluginapi.SubsessionCancelTaskResponse{OK: true, Cancelled: 1, CancelledIDs: []string{"ns-native1"}, Version: 3})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.SubsessionActionListTools:
				b, _ := json.Marshal(pluginapi.SubsessionListToolsResponse{Tools: []pluginapi.SubsessionToolInfo{{Name: "read_file", ReadOnly: true}}})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	res, err := h.CallTool("sub_probe", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool sub_probe failed: %v", err)
	}
	wantActions := []string{
		"launch", "start", "wait", "report",
		"register_task", "update_task", "get_task", "list_tasks", "cancel_task", "list_tools",
	}
	if len(seenActions) != len(wantActions) {
		t.Fatalf("seenActions = %v, want %v", seenActions, wantActions)
	}
	for i, a := range wantActions {
		if seenActions[i] != a {
			t.Fatalf("seenActions[%d] = %q, want %q", i, seenActions[i], a)
		}
		if seenSessionIDs[i] != "p1" {
			t.Fatalf("seenSessionIDs[%d] = %q, want p1", i, seenSessionIDs[i])
		}
	}

	var decoded struct {
		Launched    pluginapi.SubsessionLaunchResponse       `json:"launched"`
		Started     pluginapi.SubsessionStartResponse        `json:"started"`
		Waited      pluginapi.SubsessionWaitResponse         `json:"waited"`
		Reported    pluginapi.SubsessionReportResponse       `json:"reported"`
		Registered  pluginapi.SubsessionRegisterTaskResponse `json:"registered"`
		Updated     pluginapi.SubsessionUpdateTaskResponse   `json:"updated"`
		GotTask     pluginapi.SubsessionGetTaskResponse      `json:"gotTask"`
		ListedTasks pluginapi.SubsessionListTasksResponse    `json:"listedTasks"`
		Cancelled   pluginapi.SubsessionCancelTaskResponse   `json:"cancelled"`
		Tools       pluginapi.SubsessionListToolsResponse    `json:"tools"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if decoded.Launched.SessionID != "child-9" || !decoded.Started.OK || decoded.Waited.State != pluginapi.CollabTaskStateDone ||
		decoded.Reported.Summary != "ok" || decoded.Registered.Task.ChildSessionID != "" ||
		decoded.Updated.Version != 2 || !decoded.GotTask.Found || len(decoded.ListedTasks.Tasks) != 1 ||
		decoded.Cancelled.Cancelled != 1 || len(decoded.Tools.Tools) != 1 {
		t.Fatalf("unexpected decoded subsessions results: %+v", decoded)
	}
}

func TestReadOnlyContextQueryClientsAndCapabilityGrant(t *testing.T) {
	newProbeServer := func() *pluginsdk.Server {
		srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.ctxq", Version: "1.0.0"})
		if err := srv.Tool("ctx_probe", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
			projs, err := run.Projects().List(ctx)
			if err != nil {
				return pluginapi.ToolResult{}, err
			}
			models, err := run.Model().List(ctx)
			if err != nil {
				return pluginapi.ToolResult{}, err
			}
			perm, err := run.Permissions().Global(ctx)
			if err != nil {
				return pluginapi.ToolResult{}, err
			}
			out, _ := json.Marshal(map[string]any{
				"projects": projs,
				"models":   models,
				"perm":     perm,
			})
			return pluginapi.ToolResult{Output: out}, nil
		}); err != nil {
			t.Fatalf("Tool register: %v", err)
		}
		return srv
	}

	// 1. 未授能力时必须返回 CodePermissionDenied。
	deniedH := plugintest.New(t, newProbeServer())
	_, err := deniedH.CallTool("ctx_probe", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "context queries without grant")

	// 2. 授齐三项只读能力后完整往返。
	h := plugintest.New(t, newProbeServer(),
		plugintest.WithCapabilities(pluginapi.CapProjectsList, pluginapi.CapModelsList, pluginapi.CapPermissionsRead),
		plugintest.WithCapabilityHandler(pluginapi.CapProjectsList, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			b, _ := json.Marshal(pluginapi.ProjectsListResponse{
				Projects: []pluginapi.ProjectInfo{{ID: "p1", Name: "Demo", Path: "/ws/demo", IsDefault: true}},
				Total:    1,
			})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapModelsList, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			b, _ := json.Marshal(pluginapi.ModelsListResponse{
				Models:       []pluginapi.ModelInfo{{ID: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}},
				DefaultModel: "openai/gpt-5",
				Total:        1,
			})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapPermissionsRead, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			b, _ := json.Marshal(pluginapi.PermissionProfile{Mode: "auto"})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
	)
	res, err := h.CallTool("ctx_probe", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool ctx_probe failed: %v", err)
	}
	var got struct {
		Projects pluginapi.ProjectsListResponse `json:"projects"`
		Models   pluginapi.ModelsListResponse   `json:"models"`
		Perm     pluginapi.PermissionProfile    `json:"perm"`
	}
	if err := json.Unmarshal(res.Result.Output, &got); err != nil {
		t.Fatalf("unmarshal ctx_probe: %v", err)
	}
	if got.Projects.Total != 1 || got.Models.DefaultModel != "openai/gpt-5" || got.Perm.Mode != "auto" {
		t.Fatalf("unexpected context query results: %+v", got)
	}
}

func TestSubsessionsRequireCapabilityGrant(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.subdeny", Version: "1.0.0"})
	if err := srv.Tool("try_sub", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Subsessions().ListTools(ctx, pluginapi.SubsessionListToolsRequest{})
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	h := plugintest.New(t, srv)
	_, err := h.CallTool("try_sub", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "subsessions without grant")
}
