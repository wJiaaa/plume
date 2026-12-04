package hooks

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeExecFunc func(ctx context.Context, req ExecRequest) ExecResult

func (f fakeExecFunc) Execute(ctx context.Context, req ExecRequest) ExecResult {
	return f(ctx, req)
}

func TestAllNineEventsAndInjectionSlotsAndDualNaming(t *testing.T) {
	if len(AllEvents) != 9 {
		t.Fatalf("expected 9 events, got %d", len(AllEvents))
	}

	// 验证全部 9 个事件及精准注入槽位。
	expectedSlots := map[Event]ContextInjectionSlot{
		EventSessionStart:       SlotBeforeUserPrompt,
		EventUserPromptSubmit:   SlotAfterUserPrompt,
		EventPreToolUse:         SlotAfterToolResult,
		EventPermissionRequest:  SlotAfterToolResult,
		EventPostToolUse:        SlotAfterToolResult,
		EventPostToolUseFailure: SlotAfterToolResult,
		EventStop:               SlotContinuation,
		EventStopFailure:        SlotNone,
		EventSessionEnd:         SlotNone,
	}
	for ev, want := range expectedSlots {
		if !IsValidEvent(ev) {
			t.Fatalf("event %s should be valid", ev)
		}
		if got := InjectionSlotFor(ev); got != want {
			t.Errorf("InjectionSlotFor(%s) = %q, want %q", ev, got, want)
		}
	}

	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventSessionStart:       {{Matcher: "startup|resume", Hooks: []HookDefinition{{Name: "start", Command: "start-cmd"}}}},
			EventUserPromptSubmit:   {{Matcher: "*", Hooks: []HookDefinition{{Name: "prompt", Command: "prompt-cmd"}}}},
			EventPreToolUse:         {{Matcher: "Bash", Hooks: []HookDefinition{{Name: "pre-1", Command: "pre-1"}, {Name: "pre-2", Command: "pre-2"}}}},
			EventPermissionRequest:  {{Matcher: "write", Hooks: []HookDefinition{{Name: "perm", Command: "perm-cmd"}}}},
			EventPostToolUse:        {{Matcher: "bash", Hooks: []HookDefinition{{Name: "post", Command: "post-cmd"}}}},
			EventPostToolUseFailure: {{Matcher: "bash", Hooks: []HookDefinition{{Name: "post-fail", Command: "post-fail-cmd"}}}},
			EventStopFailure:        {{Matcher: "error|aborted|max_turns|stalled|interrupted", Hooks: []HookDefinition{{Name: "sf", Command: "sf-cmd"}}}},
			EventSessionEnd:         {{Matcher: "deleted|archived|moved|quit", Hooks: []HookDefinition{{Name: "se", Command: "se-cmd"}}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	var mu sync.Mutex
	seenStdin := map[Event]map[string]any{}
	exec := fakeExecFunc(func(_ context.Context, req ExecRequest) ExecResult {
		var payload map[string]any
		if err := json.Unmarshal(req.Stdin, &payload); err == nil {
			mu.Lock()
			seenStdin[req.Event] = payload
			mu.Unlock()
		}
		switch req.Hook.Command {
		case "start-cmd":
			// snake_case 返回 additional_context
			return ExecResult{Stdout: []byte(`{"additional_context":"session boot context"}`), ExitCode: 0}
		case "prompt-cmd":
			// camelCase 返回 additionalContext
			return ExecResult{Stdout: []byte(`{"additionalContext":"prompt hint"}`), ExitCode: 0}
		case "pre-1":
			// snake_case hook_specific_output 改参数 + allow
			return ExecResult{Stdout: []byte(`{"hook_specific_output":{"permission_decision":"allow","updated_input":{"timeout":30},"additional_context":"pre ctx"}}`), ExitCode: 0}
		case "pre-2":
			// 第二条更严 ask，聚合应取最严 ask（ask > allow）
			return ExecResult{Stdout: []byte(`{"hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"review needed"}}`), ExitCode: 0}
		case "perm-cmd":
			return ExecResult{Stdout: []byte(`{"hookSpecificOutput":{"decision":{"behavior":"allow","message":"auto approved"}}}`), ExitCode: 0}
		case "post-cmd":
			return ExecResult{Stdout: []byte(`{"additionalContext":"post ok ctx"}`), ExitCode: 0}
		case "post-fail-cmd":
			return ExecResult{Stdout: []byte(`{"additional_context":"post fail ctx"}`), ExitCode: 0}
		case "sf-cmd", "se-cmd":
			// 通知类事件即使输出 block 或退出码 2 也不应阻断
			return ExecResult{Stdout: []byte(`{"decision":"block","additionalContext":"ignored"}`), ExitCode: 0}
		default:
			return ExecResult{ExitCode: 0}
		}
	})

	eng := NewEngine(EngineConfig{Store: store, Executor: exec})
	defer func() { _ = eng.Close(context.Background()) }()

	// 1. SessionStart：单会话仅执行一次，且注入位为 before_user_prompt。
	rStart, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventSessionStart, SessionID: "s1", Source: SessionStartStartup})
	if err != nil || len(rStart.Injections) != 1 || rStart.Injections[0].Slot != SlotBeforeUserPrompt {
		t.Fatalf("SessionStart unexpected: (%+v, %v)", rStart, err)
	}
	rStartAgain, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventSessionStart, SessionID: "s1", Source: SessionStartResume})
	if err != nil || len(rStartAgain.Records) != 0 {
		t.Fatalf("SessionStart should run only once per session, got %+v", rStartAgain)
	}

	// 2. UserPromptSubmit：注入位 after_user_prompt。
	rPrompt, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventUserPromptSubmit, SessionID: "s1", Prompt: "hi"})
	if err != nil || len(rPrompt.Injections) != 1 || rPrompt.Injections[0].Slot != SlotAfterUserPrompt {
		t.Fatalf("UserPromptSubmit unexpected: (%+v, %v)", rPrompt, err)
	}

	// 3. PreToolUse：Bash 匹配小写 bash、updatedInput 生效、多条裁决取最严 ask。
	rPre, err := eng.Dispatch(context.Background(), DispatchInput{
		Event: EventPreToolUse, SessionID: "s1", CallID: "c1", ToolName: "bash", ToolInput: map[string]any{"command": "echo ok"},
	})
	if err != nil || rPre.PermissionDecision != DecisionAsk || rPre.UpdatedInput["timeout"] != float64(30) {
		t.Fatalf("PreToolUse unexpected: (%+v, %v)", rPre, err)
	}
	if len(rPre.Injections) != 1 || rPre.Injections[0].Slot != SlotAfterToolResult {
		t.Fatalf("PreToolUse injection slot mismatch: %+v", rPre.Injections)
	}

	// 4. PermissionRequest：普通非提权写文件可由 hook allow 放行。
	rPerm, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventPermissionRequest, SessionID: "s1", CallID: "c2", ToolName: "Write"})
	if err != nil || rPerm.PermissionDecision != DecisionAllow {
		t.Fatalf("PermissionRequest unexpected: (%+v, %v)", rPerm, err)
	}

	// 5. PostToolUse & PostToolUseFailure。
	rPost, _ := eng.Dispatch(context.Background(), DispatchInput{Event: EventPostToolUse, SessionID: "s1", ToolName: "Bash", ToolResponse: "ok"})
	rPostFail, _ := eng.Dispatch(context.Background(), DispatchInput{Event: EventPostToolUseFailure, SessionID: "s1", ToolName: "Bash", ToolError: "boom"})
	if len(rPost.Injections) != 1 || rPost.Injections[0].Slot != SlotAfterToolResult || len(rPostFail.Injections) != 1 {
		t.Fatalf("PostToolUse injections mismatch: post=%+v fail=%+v", rPost, rPostFail)
	}

	// 6. StopFailure & SessionEnd：仅通知不阻断不注上下文。
	for _, reason := range []string{StopFailureError, StopFailureAborted, StopFailureMaxTurns, StopFailureStalled, StopFailureInterrupted} {
		rSF, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventStopFailure, SessionID: "s1", Reason: reason})
		if err != nil || rSF.Blocked || len(rSF.Injections) != 0 || len(rSF.Records) != 1 {
			t.Fatalf("StopFailure(%s) unexpected: (%+v, %v)", reason, rSF, err)
		}
	}
	for _, reason := range []string{SessionEndDeleted, SessionEndArchived, SessionEndMoved} {
		rSE, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventSessionEnd, SessionID: "s1", Reason: reason})
		if err != nil || rSE.Blocked || len(rSE.Injections) != 0 || len(rSE.Records) != 1 {
			t.Fatalf("SessionEnd(%s) unexpected: (%+v, %v)", reason, rSE, err)
		}
	}

	// 验证 stdin 双命名字段均存在。
	mu.Lock()
	preIn := seenStdin[EventPreToolUse]
	mu.Unlock()
	if preIn["hookEventName"] != "PreToolUse" || preIn["hook_event_name"] != "PreToolUse" || preIn["toolName"] != "bash" || preIn["tool_name"] != "bash" {
		t.Fatalf("stdin missing dual naming fields: %+v", preIn)
	}
}

func TestExitCodesZeroTwoAndNonZero(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventUserPromptSubmit: {{Hooks: []HookDefinition{
				{Name: "warn-1", Command: "exit-1"},
				{Name: "block-2", Command: "exit-2"},
				{Name: "never-run", Command: "exit-0"},
			}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	called := []string{}
	exec := fakeExecFunc(func(_ context.Context, req ExecRequest) ExecResult {
		called = append(called, req.Hook.Command)
		switch req.Hook.Command {
		case "exit-1":
			return ExecResult{ExitCode: 1, Stderr: []byte("non-fatal warning")}
		case "exit-2":
			return ExecResult{ExitCode: 2, Stderr: []byte("policy violation: forbidden prompt")}
		default:
			return ExecResult{ExitCode: 0}
		}
	})

	eng := NewEngine(EngineConfig{Store: store, Executor: exec})
	res, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventUserPromptSubmit, SessionID: "s-exit", TurnID: "t1", Prompt: "test"})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !res.Blocked || res.BlockReason != "policy violation: forbidden prompt" {
		t.Fatalf("expected exit 2 block with stderr reason, got %+v", res)
	}
	// exit-1 仅告警不阻断，继续执行 exit-2；exit-2 阻断后短路，不执行 exit-0。
	if len(called) != 2 || called[0] != "exit-1" || called[1] != "exit-2" {
		t.Fatalf("unexpected execution order: %v", called)
	}
	if res.Records[0].Status != RunStatusFailed || res.Records[1].Status != RunStatusBlocked {
		t.Fatalf("unexpected record statuses: %+v", res.Records)
	}
}

func TestStopHookMaxThreeContinuations(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventStop: {{Hooks: []HookDefinition{{Name: "keep-going", Command: "stop-block"}}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	exec := fakeExecFunc(func(_ context.Context, _ ExecRequest) ExecResult {
		return ExecResult{Stdout: []byte(`{"decision":"block","reason":"run tests first","additionalContext":"check coverage"}`), ExitCode: 0}
	})
	eng := NewEngine(EngineConfig{Store: store, Executor: exec})

	for i := 1; i <= 3; i++ {
		res, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventStop, SessionID: "s-stop", TurnID: "turn-1"})
		if err != nil {
			t.Fatalf("Stop #%d err: %v", i, err)
		}
		if !res.ShouldContinue || !res.Blocked || res.ContinuationCount != i || res.StopLimitReached {
			t.Fatalf("Stop #%d expected continuation, got %+v", i, res)
		}
		if len(res.Injections) != 1 || res.Injections[0].Slot != SlotContinuation {
			t.Fatalf("Stop #%d missing continuation injection: %+v", i, res.Injections)
		}
	}

	// 第 4 次触发必须强制放行停止，防死循环！
	res4, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventStop, SessionID: "s-stop", TurnID: "turn-1"})
	if err != nil {
		t.Fatalf("Stop #4 err: %v", err)
	}
	if res4.ShouldContinue || res4.Blocked || !res4.StopLimitReached || res4.ContinuationCount != 3 {
		t.Fatalf("Stop #4 must stop loop after 3 continuations, got %+v", res4)
	}

	// 重置轮次后恢复计数。
	eng.ResetTurn("s-stop", "turn-1")
	resNew, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventStop, SessionID: "s-stop", TurnID: "turn-1"})
	if err != nil || !resNew.ShouldContinue || resNew.ContinuationCount != 1 {
		t.Fatalf("expected fresh continuation after ResetTurn, got (%+v, %v)", resNew, err)
	}
}

func TestSessionEndQuitTwoSecondCap(t *testing.T) {
	if SessionEndQuitTimeout != 2*time.Second {
		t.Fatalf("SessionEndQuitTimeout = %s, want 2s", SessionEndQuitTimeout)
	}

	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventSessionEnd: {{Matcher: "quit", Hooks: []HookDefinition{
				{Name: "stuck-1", Command: "hang-1"},
				{Name: "never-started-2", Command: "hang-2"},
			}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	secondCalled := false
	exec := fakeExecFunc(func(ctx context.Context, req ExecRequest) ExecResult {
		if req.Hook.Command == "hang-2" {
			secondCalled = true
		}
		<-ctx.Done()
		return ExecResult{ExitCode: -1, TimedOut: true, Err: ctx.Err()}
	})

	// 用 60ms 替代真实等待以便快速单测（无 time.Sleep），同时确认超时被严格应用到 quit 事件。
	eng := NewEngine(EngineConfig{Store: store, Executor: exec, QuitTimeout: 60 * time.Millisecond})
	started := time.Now()
	res, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventSessionEnd, SessionID: "s-quit", Reason: SessionEndQuit})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("SessionEnd quit err: %v", err)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("SessionEnd quit waited too long: %s", elapsed)
	}
	if secondCalled {
		t.Fatal("second hook should not start once quit deadline has expired")
	}
	if len(res.Records) != 1 || res.Records[0].Status != RunStatusTimeout {
		t.Fatalf("expected timeout record on quit cap, got %+v", res.Records)
	}
}

func TestRealProcessModeEnvAndAsyncExecution(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	workDir := t.TempDir()
	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPreToolUse: {{
				Matcher: "Bash|WebFetch",
				Hooks: []HookDefinition{
					{
						Name:    "real-proc",
						Mode:    ModeProcess,
						Command: exe,
						Args:    []string{"-test.run=TestHookHelperProcess", "--", "${CLAUDE_PROJECT_DIR}", "${CLAUDE_SESSION_ID}"},
						Env:     map[string]string{"PLUME_HOOK_HELPER": "echo-env"},
					},
					{
						Name:    "real-async",
						Mode:    ModeProcess,
						Command: exe,
						Args:    []string{"-test.run=TestHookHelperProcess"},
						Env:     map[string]string{"PLUME_HOOK_HELPER": "async-ok"},
						Async:   true,
					},
				},
			}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	eng := NewEngine(EngineConfig{Store: store})
	res, err := eng.Dispatch(context.Background(), DispatchInput{
		Event:        EventPreToolUse,
		SessionID:    "sess-real-1",
		CallID:       "call-real-1",
		WorkspaceDir: workDir,
		ToolName:     "web_fetch",
		ToolInput:    map[string]any{"url": "https://example.com"},
	})
	if err != nil {
		t.Fatalf("Dispatch real process: %v", err)
	}
	if res.UpdatedInput["project"] != workDir || res.UpdatedInput["session"] != "sess-real-1" || res.UpdatedInput["envEvent"] != "PreToolUse" {
		t.Fatalf("real process did not receive expected env/placeholders/stdin: %+v", res.UpdatedInput)
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitAsync(waitCtx); err != nil {
		t.Fatalf("WaitAsync failed: %v", err)
	}
	if err := eng.Close(waitCtx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	recs := eng.Records().RecentBySession("sess-real-1")
	foundAsyncDone := false
	for _, rec := range recs {
		if rec.HookName == "real-async" && rec.Status == RunStatusOK && rec.Async {
			foundAsyncDone = true
		}
	}
	if !foundAsyncDone {
		t.Fatalf("expected async completion record, got %+v", recs)
	}

	// 验证真实 Shell 模式退出码 2 阻断与 stderr 提取。
	shellStore := NewStore(t.TempDir())
	if err := shellStore.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPreToolUse: {{
				Matcher: "Bash",
				Hooks: []HookDefinition{{
					Name:    "real-shell-block",
					Mode:    ModeShell,
					Command: `"` + exe + `" -test.run=TestHookHelperProcess`,
					Env:     map[string]string{"PLUME_HOOK_HELPER": "exit-2"},
				}},
			}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks shell: %v", err)
	}
	shellEng := NewEngine(EngineConfig{Store: shellStore})
	defer func() { _ = shellEng.Close(context.Background()) }()
	shellRes, err := shellEng.Dispatch(context.Background(), DispatchInput{
		Event:        EventPreToolUse,
		SessionID:    "sess-shell-1",
		TurnID:       "turn-shell-1",
		WorkspaceDir: workDir,
		ToolName:     "bash",
	})
	if err != nil {
		t.Fatalf("Dispatch real shell: %v", err)
	}
	if !shellRes.Blocked || shellRes.PermissionDecision != DecisionDeny || shellRes.BlockReason != "real shell exit 2 block" {
		t.Fatalf("unexpected real shell exit 2 result: %+v", shellRes)
	}
	if !shellEng.Records().HasIssuesInTurn("sess-shell-1", "turn-shell-1") {
		t.Fatal("expected HasIssuesInTurn to report blocked hook in turn")
	}
}

// TestHookHelperProcess 是供 TestRealProcessModeEnvAndAsyncExecution 拉起的真实跨平台辅助子进程。
func TestHookHelperProcess(t *testing.T) {
	mode := os.Getenv("PLUME_HOOK_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "echo-env":
		stdinData, _ := io.ReadAll(os.Stdin)
		var in map[string]any
		_ = json.Unmarshal(stdinData, &in)
		sep := -1
		for i, arg := range os.Args {
			if arg == "--" {
				sep = i
				break
			}
		}
		argProj, argSess := "", ""
		if sep >= 0 && sep+2 < len(os.Args) {
			argProj = os.Args[sep+1]
			argSess = os.Args[sep+2]
		}
		out := map[string]any{
			"hookSpecificOutput": map[string]any{
				"updatedInput": map[string]any{
					"project":  argProj,
					"session":  argSess,
					"envEvent": os.Getenv("CLAUDE_HOOK_EVENT"),
					"stdinEv":  in["hook_event_name"],
				},
			},
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
		os.Exit(0)
	case "async-ok":
		os.Exit(0)
	case "exit-2":
		_, _ = os.Stderr.WriteString("real shell exit 2 block\n")
		os.Exit(2)
	case "quit-hold-pipe":
		// 派生一个继承 stdout 管道的短命孙进程后立即退出，模拟退出钩子遗留后台进程占住管道。
		exe, err := os.Executable()
		if err != nil {
			os.Exit(1)
		}
		child := exec.Command(exe, "-test.run=TestHookHelperProcess")
		env := make([]string, 0, len(os.Environ())+1)
		for _, kv := range os.Environ() {
			if len(kv) >= len("PLUME_HOOK_HELPER=") && kv[:len("PLUME_HOOK_HELPER=")] == "PLUME_HOOK_HELPER=" {
				continue
			}
			env = append(env, kv)
		}
		child.Env = append(env, "PLUME_HOOK_HELPER=hold-pipe-child")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(1)
		}
		if pidFile := os.Getenv("PLUME_HOOK_CHILD_PID_FILE"); pidFile != "" && child.Process != nil {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		}
		os.Exit(0)
	case "hold-pipe-child":
		timer := time.NewTimer(2500 * time.Millisecond)
		<-timer.C
		os.Exit(0)
	}
}

func TestMatcherEdgeCases(t *testing.T) {
	ok, err := Matches(EventPreToolUse, "^mcp__.*$", "mcp__github__list")
	if err != nil || !ok {
		t.Fatalf("regex matcher failed: (%v, %v)", ok, err)
	}
	ok, err = Matches(EventPreToolUse, "WebFetch", "web_fetch")
	if err != nil || !ok {
		t.Fatalf("alias matcher WebFetch <-> web_fetch failed: (%v, %v)", ok, err)
	}
	ok, err = Matches(EventPreToolUse, "Read", "ReadFile")
	if err != nil || ok {
		t.Fatalf("literal matcher Read should not partially match ReadFile: (%v, %v)", ok, err)
	}
	if _, err := Matches(EventPreToolUse, "[unclosed", "bash"); err == nil {
		t.Fatal("expected error for invalid regex matcher")
	}
}
