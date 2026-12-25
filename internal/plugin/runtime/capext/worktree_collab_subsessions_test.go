// worktree_collab_subsessions_test.go 覆盖 sessions.subsession 全部 10 动作、原子 launch LIFO 回滚零孤儿、
// 只读工具严格过滤、parent.enqueue 全部 5 动作以及父会话截断/删除级联清理事务（零 time.Sleep）。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/agentbridge"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

func openTestSessionStore(t *testing.T) *session.Store {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestCollabSubsessionLaunchFullFlowAndAll10Actions(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-1", CWD: "/repo/main", Title: "Parent", TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	for i, txt := range []string{"u0", "a1", "u2"} {
		role := llm.RoleUser
		if i == 1 {
			role = llm.RoleAssistant
		}
		if err := store.Append(ctx, parent.ID, llm.Message{
			Role: role, Content: []llm.Content{{Type: "text", Text: txt}}, Timestamp: int64(i + 1),
		}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	ledger := delivery.NewTaskLedger()
	reports := delivery.NewSpawnedReportTracker()
	var (
		mu             sync.Mutex
		initCalledWith string
		appliedPolicy  subsessions.RoleToolPolicy
		startedReqs    []subsessions.SubsessionTurnRequest
		stoppedIDs     []string
	)
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store:          store,
		TaskLedger:     ledger,
		SpawnedReports: reports,
		CreateWorktree: func(_ context.Context, req subsessions.WorktreeCreateRequest) (subsessions.WorktreeCreateResult, error) {
			return subsessions.WorktreeCreateResult{
				CWD: "/wt/" + req.SessionID, Root: "/wt/" + req.SessionID,
				Branch: "plume/session-wt", Base: "main", ProjectRoot: req.SourceCWD,
			}, nil
		},
		RunWorktreeInit: func(_ context.Context, _, _, _, wtPath string) error {
			mu.Lock()
			initCalledWith = wtPath
			mu.Unlock()
			return nil
		},
		ApplyRolePolicy: func(_ context.Context, policy subsessions.RoleToolPolicy) error {
			mu.Lock()
			appliedPolicy = policy
			mu.Unlock()
			return nil
		},
		StartTurn: func(_ context.Context, req subsessions.SubsessionTurnRequest) (string, error) {
			mu.Lock()
			startedReqs = append(startedReqs, req)
			mu.Unlock()
			return "turn-launched", nil
		},
		StopSession: func(_ context.Context, sid string) error {
			mu.Lock()
			stoppedIDs = append(stoppedIDs, sid)
			mu.Unlock()
			return nil
		},
	})

	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{
		Store:               store,
		TaskLedger:          ledger,
		SpawnedReports:      reports,
		CollabSubsessionOps: coord,
	})
	caller := testSessCaller("plume.subagents")

	// 1. launch: 原子串联建会话 + Fork(upToSeq=1) + Worktree + Init + ReportBack + RolePolicy + TaskLedger + StartTurn。
	launchAllow := []string{"read", "grep", "bash", "write_file"}
	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", pluginapi.SubsessionLaunchRequest{
		ParentSessionID:   parent.ID,
		Owner:             "plume.subagents",
		Kind:              "child",
		Title:             "Review Auth",
		Prompt:            "inspect auth flow",
		StartTurn:         true,
		ForkFromSessionID: parent.ID,
		ForkUpToSeq:       1,
		UseWorktree:       true,
		RunWorktreeInit:   true,
		ReportBack:        true,
		OriginLabel:       "auth-reviewer",
		Role:              "review",
		ReadOnly:          true,
		ToolAllowlist:     &launchAllow,
		TaskID:            "task-auth",
		ToolCallID:        "call-auth",
		Description:       "Review auth flow",
	})
	if err != nil {
		t.Fatalf("launch failed: %v", err)
	}
	var launchResp pluginapi.SubsessionLaunchResponse
	if err := json.Unmarshal(raw, &launchResp); err != nil {
		t.Fatalf("unmarshal launchResp: %v", err)
	}
	if !launchResp.OK || launchResp.SessionID == "" || launchResp.TurnID != "turn-launched" ||
		launchResp.WorktreeBranch != "plume/session-wt" || launchResp.CWD != "/wt/"+launchResp.SessionID ||
		launchResp.Task == nil || launchResp.Task.State != pluginapi.CollabTaskStateRunning {
		t.Fatalf("unexpected launchResp: %+v", launchResp)
	}
	msgs, err := store.Messages(ctx, launchResp.SessionID)
	if err != nil || len(msgs) != 2 || msgs[0].Text() != "u0" || msgs[1].Text() != "a1" {
		t.Fatalf("forked messages mismatch: len=%d err=%v", len(msgs), err)
	}
	if initCalledWith != "/wt/"+launchResp.SessionID {
		t.Fatalf("RunWorktreeInit path = %q", initCalledWith)
	}
	if !slices.Equal(appliedPolicy.ToolAllowlist, []string{"read", "grep"}) {
		t.Fatalf("readOnly policy must strip bash/write_file, got %v", appliedPolicy.ToolAllowlist)
	}
	if st := reports.SiblingWaitState(ctx, parent.ID); len(st.Active) != 1 || st.Active[0].SessionID != launchResp.SessionID {
		t.Fatalf("expected sibling registered in SpawnedReports, got %+v", st)
	}

	// Steward 权限校验在 CollabSubsessionOps 路径同样生效且绝不采用伪造 Steward。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "spawn", "", pluginapi.SubsessionLaunchRequest{
		Title: "Bad Steward", Steward: "forged.plugin",
	}); err == nil {
		t.Fatalf("unprivileged steward launch must fail")
	}
	stewardCaller := capgate.CallerIdentity{
		PluginID: "com.example.trusted", Manage: pluginapi.StewardManageSessions,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsSubsession},
			{Name: pluginapi.CapSessionManage},
		},
	}
	rawSteward, err := invokeSess(t, router, stewardCaller, pluginapi.CapSessionsSubsession, "spawn", "", pluginapi.SubsessionLaunchRequest{
		Title: "Managed Session", Steward: "forged.plugin",
	})
	if err != nil {
		t.Fatalf("authorized steward spawn failed: %v", err)
	}
	var stewardLaunch pluginapi.SubsessionLaunchResponse
	if err := json.Unmarshal(rawSteward, &stewardLaunch); err != nil || stewardLaunch.SessionID == "" {
		t.Fatalf("unexpected steward spawn resp: %s err=%v", rawSteward, err)
	}
	if sum, gErr := store.Get(ctx, stewardLaunch.SessionID); gErr != nil || sum.Steward != stewardCaller.PluginID {
		t.Fatalf("expected trusted steward %q, got %q err=%v", stewardCaller.PluginID, sum.Steward, gErr)
	}

	// 2. register_task: 登记无真实 ChildSessionID 的 provider_native 任务。
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionRegisterTask, "", pluginapi.SubsessionRegisterTaskRequest{
		Task: pluginapi.CollabTaskSnapshot{
			ID: "task-native", ParentSessionID: parent.ID, ToolCallID: "call-native",
			Owner: "plume.subagents", Origin: pluginapi.CollabTaskOriginProviderNative,
			Agent: "explore", Provider: "acme-runner", State: pluginapi.CollabTaskStateQueued,
		},
	})
	if err != nil {
		t.Fatalf("register_task failed: %v", err)
	}
	var regResp pluginapi.SubsessionRegisterTaskResponse
	if err := json.Unmarshal(raw, &regResp); err != nil || regResp.Task.ID != "task-native" || regResp.Version == 0 {
		t.Fatalf("unexpected register_task resp: %s err=%v", raw, err)
	}

	// 3. start: 续跑子会话并把 queued 本地任务推进到 running。
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionRegisterTask, "", pluginapi.SubsessionRegisterTaskRequest{
		Task: pluginapi.CollabTaskSnapshot{
			ID: "task-queued", ParentSessionID: parent.ID, ChildSessionID: launchResp.SessionID,
			Origin: pluginapi.CollabTaskOriginLocal, State: pluginapi.CollabTaskStateQueued,
		},
	})
	if err != nil {
		t.Fatalf("register queued task: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionStart, "", pluginapi.SubsessionStartRequest{
		SessionID: launchResp.SessionID, Prompt: "continue review", TaskID: "task-queued",
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	var startResp pluginapi.SubsessionStartResponse
	if err := json.Unmarshal(raw, &startResp); err != nil || !startResp.OK || startResp.TurnID != "turn-launched" {
		t.Fatalf("unexpected startResp: %s err=%v", raw, err)
	}
	if rec, ok := ledger.Get("task-queued"); !ok || rec.State != delivery.TaskRunning {
		t.Fatalf("expected task-queued transitioned to running, got %+v ok=%v", rec, ok)
	}

	// 4. update_task + get_task + list_tasks。
	resTxt := "Found 0 critical issues"
	actTxt := "scanning files"
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionUpdateTask, "", pluginapi.SubsessionUpdateTaskRequest{
		TaskID:          "task-native",
		State:           pluginapi.CollabTaskStateRunning,
		CurrentActivity: &actTxt,
		AppendActivity:  []string{"-> scan pkg/"},
		MemoryOnly:      true,
	})
	if err != nil {
		t.Fatalf("update_task memoryOnly failed: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionUpdateTask, "", pluginapi.SubsessionUpdateTaskRequest{
		TaskID:        "task-native",
		State:         pluginapi.CollabTaskStateDone,
		ResultText:    &resTxt,
		Yielded:       json.RawMessage(`{"passed":true}`),
		YieldWarnings: []string{"minor warning"},
	})
	if err != nil {
		t.Fatalf("update_task done failed: %v", err)
	}
	var updResp pluginapi.SubsessionUpdateTaskResponse
	if err := json.Unmarshal(raw, &updResp); err != nil || updResp.Task.State != pluginapi.CollabTaskStateDone || len(updResp.Task.ActivityLog) != 1 {
		t.Fatalf("unexpected update_task resp: %+v err=%v", updResp, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionGetTask, "", pluginapi.SubsessionGetTaskRequest{
		ParentSessionID: parent.ID, ToolCallID: "call-native",
	})
	if err != nil {
		t.Fatalf("get_task failed: %v", err)
	}
	var getResp pluginapi.SubsessionGetTaskResponse
	if err := json.Unmarshal(raw, &getResp); err != nil || !getResp.Found || getResp.Task.ID != "task-native" {
		t.Fatalf("unexpected get_task resp: %s err=%v", raw, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionListTasks, "", pluginapi.SubsessionListTasksRequest{
		ParentSessionID: parent.ID, Origin: pluginapi.CollabTaskOriginProviderNative,
	})
	if err != nil {
		t.Fatalf("list_tasks failed: %v", err)
	}
	var listResp pluginapi.SubsessionListTasksResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Tasks) != 1 || listResp.Tasks[0].ID != "task-native" {
		t.Fatalf("unexpected list_tasks resp: %s err=%v", raw, err)
	}

	// 5. wait: 并发事件驱动收敛（零 time.Sleep）。
	waitDone := make(chan pluginapi.SubsessionWaitResponse, 1)
	waitErr := make(chan error, 1)
	go func() {
		wRaw, wErr := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionWait, "", pluginapi.SubsessionWaitRequest{
			TaskID: "task-auth", TimeoutMs: 5000,
		})
		if wErr != nil {
			waitErr <- wErr
			return
		}
		var out pluginapi.SubsessionWaitResponse
		if uErr := json.Unmarshal(wRaw, &out); uErr != nil {
			waitErr <- uErr
			return
		}
		waitDone <- out
	}()
	// 推送终态，唤醒 Wait。
	doneTxt := "Auth check clean"
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionUpdateTask, "", pluginapi.SubsessionUpdateTaskRequest{
		TaskID: "task-auth", State: pluginapi.CollabTaskStateDone, ResultText: &doneTxt,
	}); err != nil {
		t.Fatalf("complete task-auth: %v", err)
	}
	select {
	case wErr := <-waitErr:
		t.Fatalf("wait failed: %v", wErr)
	case wRes := <-waitDone:
		if wRes.TimedOut || wRes.State != pluginapi.CollabTaskStateDone || wRes.Task == nil || wRes.Task.ResultText != doneTxt {
			t.Fatalf("unexpected wait result: %+v", wRes)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("wait did not wake after ledger update")
	}

	// 6. report: 同时验证 provider_native 空 SessionID 任务与本地子会话汇报。
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionReport, "", pluginapi.SubsessionReportRequest{
		TaskID: "task-native",
	})
	if err != nil {
		t.Fatalf("report provider_native failed: %v", err)
	}
	var repResp pluginapi.SubsessionReportResponse
	if err := json.Unmarshal(raw, &repResp); err != nil || repResp.ResultText != resTxt || repResp.Task == nil {
		t.Fatalf("unexpected provider_native report: %s err=%v", raw, err)
	}

	// 7. cancel_task: 取消活跃任务并触发 StopSession。
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionCancelTask, "", pluginapi.SubsessionCancelTaskRequest{
		TaskID: "task-queued", Reason: "user_stop", StopSession: true,
	})
	if err != nil {
		t.Fatalf("cancel_task failed: %v", err)
	}
	var cancelResp pluginapi.SubsessionCancelTaskResponse
	if err := json.Unmarshal(raw, &cancelResp); err != nil || cancelResp.Cancelled != 1 {
		t.Fatalf("unexpected cancel_task resp: %s err=%v", raw, err)
	}
	mu.Lock()
	gotStopped := slices.Clone(stoppedIDs)
	mu.Unlock()
	if !slices.Contains(gotStopped, launchResp.SessionID) {
		t.Fatalf("expected child session %q stopped on cancel_task, got %v", launchResp.SessionID, gotStopped)
	}
}

func TestCollabSubsessionLaunchLIFORollbackEveryStep(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("injected step failure")

	cases := []struct {
		name         string
		failStep     string
		wantRollback []string
	}{
		{name: "fork_missing_source", failStep: "fork", wantRollback: []string{"delete_session"}},
		{name: "worktree_create_fails", failStep: "worktree_create", wantRollback: []string{"delete_session"}},
		{name: "worktree_init_fails", failStep: "worktree_init", wantRollback: []string{"remove_worktree", "delete_session"}},
		{name: "role_policy_fails", failStep: "role_policy", wantRollback: []string{"remove_worktree", "delete_session"}},
		{name: "start_turn_fails", failStep: "start_turn", wantRollback: []string{"delete_task", "clear_role_policy", "remove_worktree", "delete_session"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := openTestSessionStore(t)
			parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
				ProjectID: "p1", CWD: "/repo/main", Title: "Parent", TitleEdited: true,
			})
			if err != nil {
				t.Fatalf("create parent: %v", err)
			}
			ledger := delivery.NewTaskLedger()
			reports := delivery.NewSpawnedReportTracker()

			var (
				mu           sync.Mutex
				rollbackLog  []string
				liveWorktree = map[string]bool{}
			)
			record := func(step string) {
				mu.Lock()
				rollbackLog = append(rollbackLog, step)
				mu.Unlock()
			}
			taskCreated := false
			unsubLedger := ledger.Subscribe(func(_ string) {
				if len(ledger.ListAll()) > 0 {
					taskCreated = true
				} else if taskCreated {
					record("delete_task")
				}
			})
			defer unsubLedger()

			coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
				Store:          store,
				TaskLedger:     ledger,
				SpawnedReports: reports,
				CreateWorktree: func(_ context.Context, req subsessions.WorktreeCreateRequest) (subsessions.WorktreeCreateResult, error) {
					if tc.failStep == "worktree_create" {
						return subsessions.WorktreeCreateResult{}, boom
					}
					mu.Lock()
					liveWorktree[req.SessionID] = true
					mu.Unlock()
					return subsessions.WorktreeCreateResult{CWD: "/wt/" + req.SessionID, Root: "/wt/" + req.SessionID, Branch: "plume/session-rb"}, nil
				},
				RemoveWorktree: func(_ context.Context, sid string) error {
					mu.Lock()
					delete(liveWorktree, sid)
					mu.Unlock()
					record("remove_worktree")
					return nil
				},
				RunWorktreeInit: func(_ context.Context, _, _, _, _ string) error {
					if tc.failStep == "worktree_init" {
						return boom
					}
					return nil
				},
				ApplyRolePolicy: func(_ context.Context, _ subsessions.RoleToolPolicy) error {
					if tc.failStep == "role_policy" {
						return boom
					}
					return nil
				},
				ClearRolePolicy: func(_ context.Context, _ string) error {
					record("clear_role_policy")
					return nil
				},
				StartTurn: func(_ context.Context, _ subsessions.SubsessionTurnRequest) (string, error) {
					if tc.failStep == "start_turn" {
						return "", boom
					}
					return "turn-ok", nil
				},
				OnSessionDeleted: func(_ context.Context, _ string) {
					record("delete_session")
				},
			})

			req := pluginapi.SubsessionLaunchRequest{
				ParentSessionID: parent.ID,
				Owner:           "plume.subagents",
				Kind:            "child",
				Title:           "Rollback Target",
				Prompt:          "do work",
				StartTurn:       true,
				UseWorktree:     true,
				RunWorktreeInit: true,
				ReportBack:      true,
				Role:            "review",
				ReadOnly:        true,
				TaskID:          "task-rb",
			}
			if tc.failStep == "fork" {
				req.ForkFromSessionID = "missing-source-session"
			}
			if _, err := coord.Launch(ctx, req); err == nil {
				t.Fatalf("expected launch to fail at %s", tc.failStep)
			}

			// 验证精确 LIFO 回滚顺序与零孤儿资源。
			if !slices.Equal(rollbackLog, tc.wantRollback) {
				t.Fatalf("rollback order = %v, want %v", rollbackLog, tc.wantRollback)
			}
			sessions, err := store.List(ctx)
			if err != nil {
				t.Fatalf("store.List: %v", err)
			}
			if len(sessions) != 1 || sessions[0].ID != parent.ID {
				t.Fatalf("orphan session left after rollback: %+v", sessions)
			}
			if len(liveWorktree) != 0 {
				t.Fatalf("orphan worktree left after rollback: %+v", liveWorktree)
			}
			if len(ledger.ListAll()) != 0 {
				t.Fatalf("orphan task left in TaskLedger: %+v", ledger.ListAll())
			}
			if st := reports.SiblingWaitState(ctx, parent.ID); len(st.Active) != 0 {
				t.Fatalf("orphan report sibling left in SpawnedReports: %+v", st)
			}
		})
	}
}

func TestCollabSubsessionListToolsStrictReadOnlyFilter(t *testing.T) {
	catalog := []pluginapi.SubsessionToolInfo{
		{Name: "read", ReadOnly: true},
		{Name: "read_file", ReadOnly: true},
		{Name: "grep", ReadOnly: true},
		{Name: "glob", ReadOnly: true},
		{Name: "ls", ReadOnly: true},
		{Name: "custom_inspect", ReadOnly: true},
		{Name: "custom_unknown", ReadOnly: false, Mutating: false},
		{Name: "write", Mutating: true},
		{Name: "write_file", Mutating: true},
		{Name: "edit", Mutating: true},
		{Name: "edit_file", Mutating: true},
		{Name: "multi_edit", Mutating: true},
		{Name: "bash", ReadOnly: true}, // 刻意伪造 ReadOnly=true，也必须被只读防线拦截
		{Name: "delete", Mutating: true},
		{Name: "delete_file", Mutating: true},
		{Name: "plugin.demo/write_note", ReadOnly: true},
		{Name: "mcp__fs__read_file", Source: "mcp", ReadOnly: true},
		{Name: "mcp__fs__delete_file", Source: "mcp", Mutating: true},
	}

	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		ListTools: func(_ context.Context, _ string) ([]pluginapi.SubsessionToolInfo, error) {
			return catalog, nil
		},
	})
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{CollabSubsessionOps: coord})
	caller := testSessCaller("plume.subagents")

	toolNames := func(req pluginapi.SubsessionListToolsRequest) []string {
		t.Helper()
		raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionListTools, "s1", req)
		if err != nil {
			t.Fatalf("list_tools failed: %v", err)
		}
		var out pluginapi.SubsessionListToolsResponse
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal list_tools: %v", err)
		}
		names := make([]string, 0, len(out.Tools))
		for _, item := range out.Tools {
			names = append(names, item.Name)
		}
		return names
	}

	// 1. ReadOnly=true 且不含 MCP：拦截全部写/执行/删除/伪造只读 bash/未知非只读工具。
	got := toolNames(pluginapi.SubsessionListToolsRequest{ReadOnly: true})
	want := []string{"read", "read_file", "grep", "glob", "ls", "custom_inspect"}
	if !slices.Equal(got, want) {
		t.Fatalf("readOnly tools = %v, want %v", got, want)
	}

	// 2. ReadOnly=true + Allowlist 包含 bash/write/edit/delete：只读边界优先，写工具绝不透传。
	got = toolNames(pluginapi.SubsessionListToolsRequest{
		ReadOnly:  true,
		Allowlist: []string{"read", "grep", "bash", "write", "edit", "delete"},
		Denylist:  []string{"grep"},
	})
	if !slices.Equal(got, []string{"read"}) {
		t.Fatalf("readOnly + allow/deny = %v, want [read]", got)
	}

	// 3. ReadOnly=true + IncludeMCP=true：放行只读 MCP 工具，仍拦截删除类 MCP 工具。
	got = toolNames(pluginapi.SubsessionListToolsRequest{ReadOnly: true, IncludeMCP: true})
	if !slices.Contains(got, "mcp__fs__read_file") || slices.Contains(got, "mcp__fs__delete_file") {
		t.Fatalf("unexpected MCP readOnly filtering: %v", got)
	}

	// 4. 自动兼容 Deps.ListTools（ToolMetaSummary 转换），含外部插件限定名与 kind="edit" 识别。
	converted := ToolMetasToSubsessionTools([]ToolMetaSummary{
		{Name: "com.plumeai.code-index/lsp", Kind: "view", Plugin: "com.plumeai.code-index"},
		{Name: "com.plumeai.code-index/symbol", Kind: "view", Plugin: "com.plumeai.code-index"},
		{Name: "com.plumeai.code-index/lsp_rename", Kind: "edit", Plugin: "com.plumeai.code-index"},
		{Name: "com.example.custom/apply_custom", Kind: "edit", Plugin: "com.example.custom"},
	})
	if len(converted) != 4 {
		t.Fatalf("expected 4 converted tools, got %d", len(converted))
	}
	if !converted[0].ReadOnly || converted[0].Mutating || !converted[1].ReadOnly || converted[1].Mutating {
		t.Fatalf("qualified lsp/symbol must be ReadOnly=true Mutating=false, got %+v", converted[:2])
	}
	if !converted[2].Mutating || converted[2].ReadOnly {
		t.Fatalf("qualified lsp_rename must be Mutating=true ReadOnly=false, got %+v", converted[2])
	}
	if !converted[3].Mutating || converted[3].ReadOnly {
		t.Fatalf("unknown edit-kind tool must be Mutating=true ReadOnly=false, got %+v", converted[3])
	}

	metaRouter := capimpl.New(capimpl.Config{})
	RegisterAll(metaRouter, Deps{
		ListTools: func(_ context.Context, _ string) ([]ToolMetaSummary, error) {
			return []ToolMetaSummary{
				{Name: "read"},
				{Name: "com.plumeai.code-index/lsp", Kind: "view", Plugin: "com.plumeai.code-index"},
				{Name: "com.plumeai.code-index/symbol", Kind: "view", Plugin: "com.plumeai.code-index"},
				{Name: "com.plumeai.code-index/lsp_rename", Kind: "edit", Plugin: "com.plumeai.code-index"},
				{Name: "bash"},
				{Name: "edit_file"},
			}, nil
		},
	})
	raw, err := invokeSess(t, metaRouter, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionListTools, "s1", pluginapi.SubsessionListToolsRequest{ReadOnly: true})
	if err != nil {
		t.Fatalf("list_tools via Deps.ListTools failed: %v", err)
	}
	var metaOut pluginapi.SubsessionListToolsResponse
	if err := json.Unmarshal(raw, &metaOut); err != nil {
		t.Fatalf("unmarshal Deps.ListTools conversion: %v", err)
	}
	metaNames := make([]string, 0, len(metaOut.Tools))
	for _, item := range metaOut.Tools {
		metaNames = append(metaNames, item.Name)
	}
	wantMeta := []string{"read", "com.plumeai.code-index/lsp", "com.plumeai.code-index/symbol"}
	if !slices.Equal(metaNames, wantMeta) {
		t.Fatalf("unexpected Deps.ListTools conversion: got %v want %v", metaNames, wantMeta)
	}
}

func TestParentQueueAll5ActionsAndCascadeCleanup(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Main", TitleEdited: true})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID, Owner: "plume.side-chat", Title: "Side", TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	otherParent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Other", TitleEdited: true})
	if err != nil {
		t.Fatalf("create other parent: %v", err)
	}

	ledger := delivery.NewTaskLedger()
	var (
		mu          sync.Mutex
		uiQueue     []session.QueueItem
		parentIdle  bool
		pumpCount   int
		sentText    string
		steeredText string
		stoppedIDs  []string
		failSync    bool
	)
	pq := NewDefaultParentQueueOps(ParentQueueConfig{
		Store:      store,
		TaskLedger: ledger,
		SyncQueueAppend: func(_ context.Context, _ string, item session.QueueItem) error {
			mu.Lock()
			defer mu.Unlock()
			if failSync {
				return errors.New("ui sync failed")
			}
			uiQueue = append(uiQueue, item)
			return nil
		},
		SyncQueueRemove: func(_ context.Context, _ string, removedIDs []string) error {
			mu.Lock()
			defer mu.Unlock()
			rm := map[string]bool{}
			for _, id := range removedIDs {
				rm[id] = true
			}
			kept := make([]session.QueueItem, 0, len(uiQueue))
			for _, it := range uiQueue {
				if !rm[it.ID] {
					kept = append(kept, it)
				}
			}
			uiQueue = kept
			return nil
		},
		IsParentIdle: func(_ context.Context, _ string) bool {
			mu.Lock()
			defer mu.Unlock()
			return parentIdle
		},
		PumpIdleQueueHead: func(_ context.Context, _ string) (string, bool) {
			mu.Lock()
			defer mu.Unlock()
			pumpCount++
			return "pumped-head", true
		},
		SendSession: func(_ context.Context, _, text string) (string, error) {
			mu.Lock()
			sentText = text
			mu.Unlock()
			return "turn-parent-1", nil
		},
		SteerSession: func(_ context.Context, _, text string) error {
			mu.Lock()
			steeredText = text
			mu.Unlock()
			return nil
		},
		StopSession: func(_ context.Context, sid string) error {
			mu.Lock()
			stoppedIDs = append(stoppedIDs, sid)
			mu.Unlock()
			return nil
		},
	})

	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store, TaskLedger: ledger, ParentQueueOps: pq})
	caller := testSessCaller("plume.side-chat")

	// 1. enqueue（忙碌态不推泵，SQLite 与 UI 双写成功）。
	raw, err := invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionEnqueue, "", pluginapi.ParentEnqueueRequest{
		ParentSessionID: parent.ID, ChildID: child.ID, TaskID: "sc-task-1", Origin: "child",
		Title: "Run checks", Text: "please run tests", PumpIfIdle: true,
	})
	if err != nil {
		t.Fatalf("enqueue busy failed: %v", err)
	}
	var enqResp pluginapi.ParentEnqueueResponse
	if err := json.Unmarshal(raw, &enqResp); err != nil || !enqResp.OK || !enqResp.Queued || enqResp.Pumped || enqResp.QueueLen != 1 {
		t.Fatalf("unexpected busy enqueue resp: %s err=%v", raw, err)
	}

	// 2. enqueue（空闲态立即触发 PumpIdleQueueHead）。
	mu.Lock()
	parentIdle = true
	mu.Unlock()
	raw, err = invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionEnqueue, "", pluginapi.ParentEnqueueRequest{
		ParentSessionID: parent.ID, ChildID: child.ID, TaskID: "sc-task-2", Origin: "child",
		Text: "second task", PumpIfIdle: true,
	})
	if err != nil {
		t.Fatalf("enqueue idle failed: %v", err)
	}
	if err := json.Unmarshal(raw, &enqResp); err != nil || !enqResp.Pumped || pumpCount != 1 || len(uiQueue) != 2 {
		t.Fatalf("unexpected idle enqueue resp=%s pumpCount=%d uiQueue=%d", raw, pumpCount, len(uiQueue))
	}

	// UI 同步失败时回滚 SQLite 条目，保持队列长度不变。
	mu.Lock()
	failSync = true
	mu.Unlock()
	if _, err := invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionEnqueue, "", pluginapi.ParentEnqueueRequest{
		ParentSessionID: parent.ID, Text: "must rollback",
	}); err == nil {
		t.Fatalf("expected enqueue failure when SyncQueueAppend errors")
	}
	mu.Lock()
	failSync = false
	mu.Unlock()
	if q, _ := store.ListQueue(ctx, parent.ID); len(q) != 2 {
		t.Fatalf("SQLite queue leaked failed item: len=%d", len(q))
	}

	// 3. list + send + steer + clear。
	raw, err = invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionList, "", pluginapi.ParentEnqueueListRequest{
		ParentSessionID: parent.ID, ChildID: child.ID,
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var listResp pluginapi.ParentEnqueueListResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Items) != 2 || listResp.Items[0].TaskID != "sc-task-1" {
		t.Fatalf("unexpected list resp: %s err=%v", raw, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionSend, "", pluginapi.ParentEnqueueRequest{
		ParentSessionID: parent.ID, Text: "send immediately",
	})
	if err != nil || sentText != "send immediately" {
		t.Fatalf("send failed: text=%q err=%v raw=%s", sentText, err, raw)
	}

	if _, err := invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionSteer, "", pluginapi.ParentEnqueueRequest{
		ParentSessionID: parent.ID, Text: "steer direction",
	}); err != nil || steeredText != "steer direction" {
		t.Fatalf("steer failed: text=%q err=%v", steeredText, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapParentEnqueue, pluginapi.ParentEnqueueActionClear, "", pluginapi.ParentEnqueueClearRequest{
		ParentSessionID: parent.ID, TaskID: "sc-task-1",
	})
	if err != nil {
		t.Fatalf("clear by taskId failed: %v", err)
	}
	var clearResp pluginapi.ParentEnqueueClearResponse
	if err := json.Unmarshal(raw, &clearResp); err != nil || clearResp.Cleared != 1 || clearResp.QueueLen != 1 || len(uiQueue) != 1 {
		t.Fatalf("unexpected clear resp: %s uiQueue=%d err=%v", raw, len(uiQueue), err)
	}

	// 4. CascadeParentTruncated: 按 removedToolCallIDs 清除已撤回回合的历史已完结任务并归档子会话，
	// 取消其余父会话活跃任务、停跑子会话、清空协作排队项，保留用户排队项与他人任务。
	retractedChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID, Owner: "plume.subagents", Title: "retracted child",
	})
	if err != nil {
		t.Fatalf("create retracted child: %v", err)
	}
	if _, err := store.Enqueue(ctx, parent.ID, session.QueueItem{ID: "user-q-1", Text: "human note", Origin: "user"}); err != nil {
		t.Fatalf("enqueue user item: %v", err)
	}
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-retracted-done", ParentSessionID: parent.ID, ChildSessionID: retractedChild.ID,
		ToolCallID: "tc-retracted-1", State: delivery.TaskDone,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-local", ParentSessionID: parent.ID, ChildSessionID: child.ID, State: delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-native", ParentSessionID: parent.ID, Origin: delivery.TaskOriginProviderNative, State: delivery.TaskQueued,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-other", ParentSessionID: otherParent.ID, State: delivery.TaskRunning,
	})

	truncRes, err := pq.CascadeParentTruncated(ctx, parent.ID, []string{"tc-retracted-1"})
	if err != nil {
		t.Fatalf("CascadeParentTruncated failed: %v", err)
	}
	if len(truncRes.RemovedTaskIDs) != 1 || truncRes.RemovedTaskIDs[0] != "t-retracted-done" ||
		!slices.Equal(truncRes.ArchivedSessionIDs, []string{retractedChild.ID}) {
		t.Fatalf("expected retracted task removed and child archived: %+v", truncRes)
	}
	if _, exists := ledger.Get("t-retracted-done"); exists {
		t.Fatal("retracted completed task must be removed from TaskLedger")
	}
	if archSum, getErr := store.Get(ctx, retractedChild.ID); getErr != nil || !archSum.Archived {
		t.Fatalf("retracted child session must be archived: sum=%+v err=%v", archSum, getErr)
	}
	if len(truncRes.CancelledTaskIDs) != 2 || !slices.Equal(truncRes.StoppedSessionIDs, []string{child.ID}) || len(truncRes.ClearedQueueIDs) != 1 {
		t.Fatalf("unexpected truncate cascade result: %+v", truncRes)
	}
	if rec, ok := ledger.Get("t-local"); !ok || rec.State != delivery.TaskStopped || rec.StopReason != delivery.TaskStopParentTruncated {
		t.Fatalf("expected t-local stopped by parent_truncated, got %+v", rec)
	}
	if rec, ok := ledger.Get("t-other"); !ok || rec.State != delivery.TaskRunning {
		t.Fatalf("other parent task must stay running, got %+v", rec)
	}
	remQueue, _ := store.ListQueue(ctx, parent.ID)
	if len(remQueue) != 1 || remQueue[0].ID != "user-q-1" {
		t.Fatalf("expected user queue item preserved after truncate, got %+v", remQueue)
	}

	// 5. CascadeParentDeleted: 取消活跃任务并彻底清除账本记录与全部剩余排队项。
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-del-active", ParentSessionID: parent.ID, ChildSessionID: child.ID, State: delivery.TaskRunning,
	})
	delRes, err := pq.CascadeParentDeleted(ctx, parent.ID)
	if err != nil {
		t.Fatalf("CascadeParentDeleted failed: %v", err)
	}
	if !slices.Contains(delRes.CancelledTaskIDs, "t-del-active") || len(delRes.ClearedQueueIDs) != 1 {
		t.Fatalf("unexpected delete cascade result: %+v", delRes)
	}
	if len(ledger.ListForParent(parent.ID)) != 0 {
		t.Fatalf("expected all parent tasks deleted from ledger")
	}
	if qAfterDel, _ := store.ListQueue(ctx, parent.ID); len(qAfterDel) != 0 {
		t.Fatalf("expected all parent queue items cleared on delete, got %+v", qAfterDel)
	}
	if !slices.Contains(stoppedIDs, child.ID) {
		t.Fatalf("expected child session stopped during cascades, got %v", stoppedIDs)
	}
}

func TestCollabSubsessionLaunchSubagentKindAndOwnerChildOrigin(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	ledger := delivery.NewTaskLedger()
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-1", CWD: "/repo/app", Title: "parent",
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store:      store,
		TaskLedger: ledger,
	})

	// 1. Kind:"subagent" 携带 Name + Owner 必须建为子会话并落 TaskOriginLocal，不可误落 SpawnedFrom/TaskOriginSpawn。
	subResp, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		ParentSessionID: parent.ID,
		Owner:           "plume.subagents",
		Kind:            "subagent",
		Name:            "explorer",
		Title:           "代码探索子任务",
		Role:            "explorer",
		TaskID:          "task-sub-1",
	})
	if err != nil {
		t.Fatalf("launch subagent failed: %v", err)
	}
	subSum, err := store.Get(ctx, subResp.SessionID)
	if err != nil {
		t.Fatalf("get subagent session: %v", err)
	}
	if subSum.ParentSessionID != parent.ID || subSum.Owner != "plume.subagents" || subSum.SpawnedFromMeta != nil {
		t.Fatalf("subagent must be child session without SpawnedFromMeta, got %+v", subSum)
	}
	subTask, ok := ledger.Get("task-sub-1")
	if !ok || subTask.Origin != delivery.TaskOriginLocal || subTask.Owner != "plume.subagents" {
		t.Fatalf("expected subagent task origin=local owner=plume.subagents, got ok=%v rec=%+v", ok, subTask)
	}

	// 2. Kind:"sidechat" 携带 Owner 建为子会话并落 TaskOriginSidechat。
	sideResp, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		ParentSessionID: parent.ID,
		Owner:           "plume.side-chat",
		Kind:            "sidechat",
		Title:           "侧聊 1",
		TaskID:          "task-side-1",
	})
	if err != nil {
		t.Fatalf("launch sidechat failed: %v", err)
	}
	sideSum, err := store.Get(ctx, sideResp.SessionID)
	if err != nil {
		t.Fatalf("get sidechat session: %v", err)
	}
	if sideSum.ParentSessionID != parent.ID || sideSum.Owner != "plume.side-chat" || sideSum.SpawnedFromMeta != nil {
		t.Fatalf("sidechat must be child session without SpawnedFromMeta, got %+v", sideSum)
	}
	sideTask, ok := ledger.Get("task-side-1")
	if !ok || sideTask.Origin != delivery.TaskOriginSidechat {
		t.Fatalf("expected sidechat task origin=sidechat, got ok=%v rec=%+v", ok, sideTask)
	}

	// 3. Kind:"spawn" 仍创建顶层 SpawnedFrom 会话并落 TaskOriginSpawn。
	spawnResp, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		ParentSessionID: parent.ID,
		Owner:           "plume.spawn-session",
		Kind:            "spawn",
		Name:            "worker-a",
		Title:           "独立派生会话",
		ReportBack:      true,
		TaskID:          "task-spawn-1",
	})
	if err != nil {
		t.Fatalf("launch spawn failed: %v", err)
	}
	spawnSum, err := store.Get(ctx, spawnResp.SessionID)
	if err != nil {
		t.Fatalf("get spawn session: %v", err)
	}
	if spawnSum.ParentSessionID != "" || spawnSum.SpawnedFromMeta == nil || spawnSum.SpawnedFromMeta.SessionID != parent.ID {
		t.Fatalf("spawn must be top-level session with SpawnedFromMeta, got %+v", spawnSum)
	}
	spawnTask, ok := ledger.Get("task-spawn-1")
	if !ok || spawnTask.Origin != delivery.TaskOriginSpawn {
		t.Fatalf("expected spawn task origin=spawn, got ok=%v rec=%+v", ok, spawnTask)
	}
}

func TestCollabSubsessionCancelTaskCrossPluginIsolation(t *testing.T) {
	ledger := delivery.NewTaskLedger()
	var (
		mu      sync.Mutex
		stopped []string
	)
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		TaskLedger: ledger,
		StopSession: func(_ context.Context, sid string) error {
			mu.Lock()
			stopped = append(stopped, sid)
			mu.Unlock()
			return nil
		},
	})
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{TaskLedger: ledger, CollabSubsessionOps: coord})
	sideCaller := testSessCaller("plume.side-chat")
	subCaller := testSessCaller("plume.subagents")

	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "task-side-1", ParentSessionID: "parent-1", ChildSessionID: "child-side-1",
		Owner: "plume.side-chat", Origin: delivery.TaskOriginSidechat, State: delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "task-sub-1", ParentSessionID: "parent-1", ChildSessionID: "child-sub-1",
		Owner: "plume.subagents", Origin: delivery.TaskOriginLocal, State: delivery.TaskRunning,
	})

	// 1. side-chat 发起 CancelAll 只能取消自身任务与子会话，绝不误伤 subagents。
	cancelAllRaw, err := invokeSess(t, router, sideCaller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionCancelTask, "", pluginapi.SubsessionCancelTaskRequest{
		ParentSessionID: "parent-1", CancelAll: true, StopSession: true, Reason: "discard_plan",
	})
	if err != nil {
		t.Fatalf("side-chat cancelAll failed: %v", err)
	}
	var cancelAllResp pluginapi.SubsessionCancelTaskResponse
	if err := json.Unmarshal(cancelAllRaw, &cancelAllResp); err != nil {
		t.Fatalf("decode cancelAllResp: %v", err)
	}
	if cancelAllResp.Cancelled != 1 || !slices.Equal(cancelAllResp.CancelledIDs, []string{"task-side-1"}) {
		t.Fatalf("expected only task-side-1 cancelled, got %+v", cancelAllResp)
	}
	if rec, ok := ledger.Get("task-sub-1"); !ok || rec.State != delivery.TaskRunning {
		t.Fatalf("subagents task must stay running, got ok=%v rec=%+v", ok, rec)
	}
	mu.Lock()
	if !slices.Equal(stopped, []string{"child-side-1"}) {
		mu.Unlock()
		t.Fatalf("expected only child-side-1 stopped, got %v", stopped)
	}
	mu.Unlock()

	// 2. side-chat 试图按 TaskID 跨插件取消 subagents 任务必须被拒绝（PermissionDenied）。
	_, err = invokeSess(t, router, sideCaller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionCancelTask, "", pluginapi.SubsessionCancelTaskRequest{
		TaskID: "task-sub-1", StopSession: true,
	})
	var pe *pluginapi.Error
	if !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied on cross-plugin cancel, got %v", err)
	}
	if rec, ok := ledger.Get("task-sub-1"); !ok || rec.State != delivery.TaskRunning {
		t.Fatalf("subagents task must remain running after rejected cross-plugin cancel, got %+v", rec)
	}

	// 3. subagents 发起 CancelAll 正常取消自身任务并停跑自身子会话。
	subCancelRaw, err := invokeSess(t, router, subCaller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionCancelTask, "", pluginapi.SubsessionCancelTaskRequest{
		ParentSessionID: "parent-1", CancelAll: true, StopSession: true,
	})
	if err != nil {
		t.Fatalf("subagents cancelAll failed: %v", err)
	}
	var subCancelResp pluginapi.SubsessionCancelTaskResponse
	if err := json.Unmarshal(subCancelRaw, &subCancelResp); err != nil || subCancelResp.Cancelled != 1 || !slices.Equal(subCancelResp.CancelledIDs, []string{"task-sub-1"}) {
		t.Fatalf("expected task-sub-1 cancelled by subagents, got %s err=%v", subCancelRaw, err)
	}
	mu.Lock()
	if !slices.Equal(stopped, []string{"child-side-1", "child-sub-1"}) {
		mu.Unlock()
		t.Fatalf("expected child-sub-1 stopped by subagents, got %v", stopped)
	}
	mu.Unlock()
}

// TestCollabSubsessionLaunchKeepsPermissionMode 验证启动请求里的权限档位规整后记在会话上；不认识的值按没给处理，不会写进会话。
func TestCollabSubsessionLaunchKeepsPermissionMode(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{Store: store})
	for _, tc := range []struct{ in, want string }{{" ASK ", "ask"}, {"auto", "auto"}, {"full", ""}, {"bypass", ""}, {"inherit", ""}, {"root", ""}, {"", ""}} {
		resp, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
			CWD: "/repo/app", Owner: "plume.bots", Title: "成员", PermissionMode: tc.in,
		})
		if err != nil {
			t.Fatalf("launch with permission %q: %v", tc.in, err)
		}
		sum, err := store.Get(ctx, resp.SessionID)
		if err != nil {
			t.Fatalf("get session: %v", err)
		}
		if sum.PermissionMode != tc.want {
			t.Fatalf("permission %q should be stored as %q, got %q", tc.in, tc.want, sum.PermissionMode)
		}
	}
}

// TestCollabSubsessionStartUpdatesPermissionMode 验证每轮开轮带的权限档位先落到会话上再开轮，并随开轮请求交给宿主；
// 没带或不认识的值不动会话上原来的档位。
func TestCollabSubsessionStartUpdatesPermissionMode(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	var passed []string
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store: store,
		StartTurn: func(_ context.Context, req subsessions.SubsessionTurnRequest) (string, error) {
			passed = append(passed, req.PermissionMode)
			return "turn-1", nil
		},
	})
	resp, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{CWD: "/repo/app", Owner: "plume.bots", Title: "成员", PermissionMode: "auto"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	for _, tc := range []struct{ in, stored, passed string }{
		{"ask", "ask", "ask"}, {"", "ask", ""}, {"root", "ask", ""}, {" AUTO ", "auto", "auto"},
	} {
		if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{SessionID: resp.SessionID, Prompt: "继续", PermissionMode: tc.in}); err != nil {
			t.Fatalf("start with permission %q: %v", tc.in, err)
		}
		sum, err := store.Get(ctx, resp.SessionID)
		if err != nil {
			t.Fatalf("get session: %v", err)
		}
		if sum.PermissionMode != tc.stored || passed[len(passed)-1] != tc.passed {
			t.Fatalf("start with %q: stored=%q passed=%q, want stored=%q passed=%q", tc.in, sum.PermissionMode, passed[len(passed)-1], tc.stored, tc.passed)
		}
	}
}

// TestCollabSubsessionReportListsLastTurnChangedFiles 验证结果里的改动文件只取最近一轮宿主记下的：
// 从最后一条用户发起的消息算起，中途插话不算新的一轮；工具结果和回合上的改动记录合在一起按先后去重。
func TestCollabSubsessionReportListsLastTurnChangedFiles(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: "/repo/app", Title: "成员"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	text := func(role, txt string) llm.Message {
		return llm.Message{Role: role, Content: []llm.Content{{Type: "text", Text: txt}}}
	}
	changed := func(paths ...string) llm.Message {
		return llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "t", Changes: &llm.FileChangeRef{Paths: paths}}}}
	}
	steer := text(llm.RoleUser, "顺便改 d")
	steer.Steered = true
	final := text(llm.RoleAssistant, "改好了")
	final.FileChanges = &llm.FileChangeRef{Paths: []string{"d.go", "c.go"}}
	for i, m := range []llm.Message{
		text(llm.RoleUser, "改 a"), changed("a.go"), text(llm.RoleAssistant, "好了"),
		text(llm.RoleUser, "改 b 和 c"), changed("b.go", "c.go"), steer, changed("b.go", " "), final,
	} {
		m.Timestamp = int64(i + 1)
		if err := store.Append(ctx, sum.ID, m); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{Store: store})
	resp, err := coord.Report(ctx, pluginapi.SubsessionReportRequest{SessionID: sum.ID})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if want := []string{"b.go", "c.go", "d.go"}; !slices.Equal(resp.ChangedFiles, want) || resp.ResultText != "改好了" {
		t.Fatalf("changed=%q result=%q, want changed=%q result=改好了", resp.ChangedFiles, resp.ResultText, want)
	}
}

// TestCollabSubsessionLaunchRecordsApprovalScope 验证插件开会话时给的批准共享域加上发起插件的 ID 记在会话上：
// 两个插件填同一个名字也互不相通；不给就不记；太长的拒绝。
func TestCollabSubsessionLaunchRecordsApprovalScope(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store, CollabSubsessionOps: subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{Store: store})})
	launch := func(plugin, scope string) (string, error) {
		raw, err := invokeSess(t, router, testSessCaller(plugin), pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "",
			pluginapi.SubsessionLaunchRequest{CWD: "/repo/app", Owner: plugin, Title: "成员", ApprovalScope: scope})
		if err != nil {
			return "", err
		}
		var res pluginapi.SubsessionLaunchResponse
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("decode launch: %v", err)
		}
		sum, err := store.Get(ctx, res.SessionID)
		if err != nil {
			t.Fatalf("get session: %v", err)
		}
		return sum.ApprovalScope, nil
	}
	for _, tc := range []struct{ plugin, scope, want string }{
		{"plume.bots", " bots:g1 ", "plume.bots/bots:g1"},
		{"plume.subagents", "bots:g1", "plume.subagents/bots:g1"},
		{"plume.bots", "", ""},
	} {
		if got, err := launch(tc.plugin, tc.scope); err != nil || got != tc.want {
			t.Fatalf("%s 给 %q：got=%q err=%v，want %q", tc.plugin, tc.scope, got, err, tc.want)
		}
	}
	if _, err := launch("plume.bots", strings.Repeat("x", subsessions.MaxApprovalScopeBytes+1)); err == nil {
		t.Fatal("太长的批准共享域应拒绝")
	}
}

// TestCollabSubsessionStartBackfillsApprovalScope 验证开会话时还没有批准共享域的老会话：插件开轮时带上域，
// 宿主加上插件前缀记到会话上，下一次工具调用就带着它；不带的开轮不改原值，太长的拒绝。
func TestCollabSubsessionStartBackfillsApprovalScope(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store, CollabSubsessionOps: subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store:     store,
		StartTurn: func(context.Context, subsessions.SubsessionTurnRequest) (string, error) { return "turn-1", nil },
	})})
	caller := testSessCaller("plume.bots")
	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "",
		pluginapi.SubsessionLaunchRequest{CWD: "/repo/app", Owner: "plume.bots", Title: "老会话"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	var launched pluginapi.SubsessionLaunchResponse
	if err := json.Unmarshal(raw, &launched); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	start := func(scope string) error {
		_, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionStart, "",
			pluginapi.SubsessionStartRequest{SessionID: launched.SessionID, Prompt: "看看", ApprovalScope: scope})
		return err
	}
	// 下一次工具调用走真实的插件工具适配器，看它带出的批准共享域。
	var got []string
	reg := agent.NewRegistry()
	bridge := agentbridge.New(reg, toolInvokerFunc(func(call pluginapi.ToolCall) {
		got = append(got, call.ApprovalScope)
	}), nil, nil)
	bridge.SyncPluginTools("plume.browser", []pluginapi.ToolDef{{Name: "browser_open", Description: "open", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	nextToolCall := func() string {
		t.Helper()
		tool, ok := reg.LookupFor(launched.SessionID, "plume.browser/browser_open", bridge.ToolFilter())
		if !ok {
			t.Fatal("tool not found")
		}
		tool.Execute(ctx, &agent.ToolContext{SessionID: launched.SessionID, Store: store}, json.RawMessage(`{}`))
		return got[len(got)-1]
	}
	if scope := nextToolCall(); scope != "" {
		t.Fatalf("老会话还没记批准共享域，工具调用不该带，got=%q", scope)
	}
	for _, step := range []struct{ give, want string }{{"bots:g1", "plume.bots/bots:g1"}, {"", "plume.bots/bots:g1"}} {
		if err := start(step.give); err != nil {
			t.Fatalf("start with %q: %v", step.give, err)
		}
		if scope := nextToolCall(); scope != step.want {
			t.Fatalf("开轮带 %q 后，下一次工具调用应带 %q，got=%q", step.give, step.want, scope)
		}
	}
	if err := start(strings.Repeat("x", subsessions.MaxApprovalScopeBytes+1)); err == nil {
		t.Fatal("太长的批准共享域应拒绝")
	}
	if scope := nextToolCall(); scope != "plume.bots/bots:g1" {
		t.Fatalf("拒绝的开轮不该改掉原值，got=%q", scope)
	}
}

// toolInvokerFunc 把收到的工具调用交给回调记下，再回一个成功结果。
type toolInvokerFunc func(pluginapi.ToolCall)

func (f toolInvokerFunc) CallToolWithContext(_ context.Context, _ string, call pluginapi.ToolCall, _ func(pluginapi.ToolProgress)) (pluginapi.ToolResult, error) {
	f(call)
	return pluginapi.ToolResult{Content: "ok"}, nil
}

type recordingFallbackSessionOps struct {
	fakeSessionOps
	launchRaw       json.RawMessage
	startSessionCnt int
}

func (r *recordingFallbackSessionOps) LaunchSession(_ context.Context, params json.RawMessage) (any, error) {
	r.launchRaw = append(json.RawMessage(nil), params...)
	return map[string]any{"sessionId": "fallback-sess"}, nil
}

func (r *recordingFallbackSessionOps) StartSession(ctx context.Context, sessionID, prompt string) (any, error) {
	r.startSessionCnt++
	return r.fakeSessionOps.StartSession(ctx, sessionID, prompt)
}

// TestFallbackSubLaunchAndSubStartEnforceUnifiedPolicy 验证未配置 CollabSubsessionOps 时，
// 回退路径 subLaunch/subStart 仍走 subsessions.NormalizeLaunchPolicy + ApplyLaunchPolicy 单一权威策略。
func TestFallbackSubLaunchAndSubStartEnforceUnifiedPolicy(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	sess, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: "/repo/app", Owner: "plume.bots", Title: "fallback"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	ops := &recordingFallbackSessionOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store, SessionOps: ops})
	caller := testSessCaller("plume.bots")

	// 1. 回退 launch：合法 permissionMode 规整小写，approvalScope 加插件前缀；未知权限被抹除，超长作用域拒绝。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", map[string]any{
		"cwd": "/repo/app", "permissionMode": " AUTO ", "approvalScope": " team-1 ",
	}); err != nil {
		t.Fatalf("fallback launch valid: %v", err)
	}
	var gotLaunch map[string]string
	if err := json.Unmarshal(ops.launchRaw, &gotLaunch); err != nil {
		t.Fatalf("unmarshal launchRaw: %v", err)
	}
	if gotLaunch["permissionMode"] != "auto" || gotLaunch["approvalScope"] != "plume.bots/team-1" {
		t.Fatalf("fallback launch policy mismatch: %+v", gotLaunch)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", map[string]any{
		"cwd": "/repo/app", "permissionMode": "root",
	}); err != nil {
		t.Fatalf("fallback launch unknown perm: %v", err)
	}
	var gotStripped map[string]any
	if err := json.Unmarshal(ops.launchRaw, &gotStripped); err != nil {
		t.Fatalf("unmarshal stripped launchRaw: %v", err)
	}
	if _, exists := gotStripped["permissionMode"]; exists {
		t.Fatalf("unknown permissionMode must be stripped in fallback launch: %+v", gotStripped)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", map[string]any{
		"approvalScope": strings.Repeat("x", subsessions.MaxApprovalScopeBytes+1),
	}); err == nil {
		t.Fatal("fallback launch must reject oversized approvalScope")
	}

	// 2. 回退 start：与协调器一样持久化规整后的权限档位与带插件前缀的批准共享域，并拒绝超长作用域。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionStart, "", map[string]any{
		"sessionId": sess.ID, "prompt": "go", "permissionMode": " ASK ", "approvalScope": " grp-2 ",
	}); err != nil {
		t.Fatalf("fallback start valid: %v", err)
	}
	updated, err := store.Get(ctx, sess.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if updated.PermissionMode != "ask" || updated.ApprovalScope != "plume.bots/grp-2" {
		t.Fatalf("fallback start stored policy mismatch: perm=%q scope=%q", updated.PermissionMode, updated.ApprovalScope)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionStart, "", map[string]any{
		"sessionId": sess.ID, "prompt": "go", "approvalScope": strings.Repeat("y", subsessions.MaxApprovalScopeBytes+1),
	}); err == nil {
		t.Fatal("fallback start must reject oversized approvalScope")
	}

	// 3. 回退 launch 大小写混合键（PascalCase/MixedCase）不得绕过未知权限清洗与跨插件 ApprovalScope 隔离。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", map[string]any{
		"cwd": "/repo/app", "PermissionMode": "root", "ApprovalScope": "other.plugin/team-case",
	}); err != nil {
		t.Fatalf("fallback launch mixed-case keys: %v", err)
	}
	var gotMixed map[string]any
	if err := json.Unmarshal(ops.launchRaw, &gotMixed); err != nil {
		t.Fatalf("unmarshal mixed-case launchRaw: %v", err)
	}
	for k := range gotMixed {
		if strings.EqualFold(k, "permissionMode") {
			t.Fatalf("mixed-case unknown permissionMode key %q must be stripped: %+v", k, gotMixed)
		}
		if strings.EqualFold(k, "approvalScope") && k != "approvalScope" {
			t.Fatalf("non-canonical approvalScope key %q must not survive rewrite: %+v", k, gotMixed)
		}
	}
	if gotMixed["approvalScope"] != "plume.bots/other.plugin/team-case" {
		t.Fatalf("mixed-case ApprovalScope must be namespaced to caller plugin, got %+v", gotMixed)
	}

	// 4. 回退 start 缺少 Store 且携带非空策略时必须失败阻断，不得继续调用 StartSession。
	noStoreOps := &recordingFallbackSessionOps{}
	noStoreRouter := capimpl.New(capimpl.Config{})
	RegisterAll(noStoreRouter, Deps{SessionOps: noStoreOps})
	if _, err := invokeSess(t, noStoreRouter, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionStart, "", map[string]any{
		"sessionId": sess.ID, "prompt": "blocked", "permissionMode": "ask",
	}); err == nil {
		t.Fatal("fallback start with non-empty policy and nil store must fail closed")
	}
	if noStoreOps.startSessionCnt != 0 {
		t.Fatalf("StartSession must not run when ApplyLaunchPolicy fails, got %d calls", noStoreOps.startSessionCnt)
	}
}
