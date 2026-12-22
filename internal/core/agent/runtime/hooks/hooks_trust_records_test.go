package hooks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"plume/internal/core/agent/runtime/telemetry"
)

func TestFingerprintDeterminismAndWorktreeIndependentTrust(t *testing.T) {
	enabledTrue := true
	enabledFalse := false
	h1 := HookDefinition{
		ID:            "h1",
		Name:          "Old Name",
		Description:   "Old desc",
		StatusMessage: "running",
		Command:       "echo hello",
		Env:           map[string]string{"B": "2", "A": "1"},
		Enabled:       &enabledTrue,
	}
	h2 := HookDefinition{
		ID:            "h2",
		Name:          "Renamed",
		Description:   "New desc",
		StatusMessage: "checking",
		Command:       "echo hello",
		Env:           map[string]string{"A": "1", "B": "2"},
		Enabled:       &enabledFalse,
	}
	// 仅改变开关与展示信息，内容指纹必须完全一致。
	fp1 := Fingerprint(EventPreToolUse, "Bash", h1)
	fp2 := Fingerprint(EventPreToolUse, "Bash", h2)
	if fp1 != fp2 || len(fp1) != 64 {
		t.Fatalf("fingerprint should ignore enabled/display metadata: %s vs %s", fp1, fp2)
	}

	// 命令、参数、匹配器任一变化都必须产生全新指纹。
	hChangedCmd := h1
	hChangedCmd.Command = "echo modified"
	if Fingerprint(EventPreToolUse, "Bash", hChangedCmd) == fp1 {
		t.Fatal("command change must invalidate fingerprint")
	}
	if Fingerprint(EventPreToolUse, "Write", h1) == fp1 {
		t.Fatal("matcher change must invalidate fingerprint")
	}

	// 同一仓库下的两个不同工作树路径必须完全独立存储信任！
	dataDir := t.TempDir()
	wtMain := t.TempDir()
	wtFeature := t.TempDir()
	projectCfg := `{"hooks":{"events":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo project-guard"}]}]}}}`
	for _, ws := range []string{wtMain, wtFeature} {
		if err := os.MkdirAll(filepath.Join(ws, ".plume"), 0o755); err != nil {
			t.Fatalf("mkdir .plume: %v", err)
		}
		if err := os.WriteFile(filepath.Join(ws, ".plume", "config.json"), []byte(projectCfg), 0o644); err != nil {
			t.Fatalf("write config.json: %v", err)
		}
	}

	store := NewStore(dataDir)
	inspMain := store.InspectWorkspace(wtMain)
	inspFeat := store.InspectWorkspace(wtFeature)
	if len(inspMain.Pending) != 1 || len(inspMain.Trusted) != 0 || len(inspFeat.Pending) != 1 {
		t.Fatalf("both worktrees should start pending: main=%+v feat=%+v", inspMain, inspFeat)
	}
	fp := inspMain.Pending[0].Fingerprint

	// 仅在 wtMain 批准该指纹。
	if err := store.Approve(wtMain, fp); err != nil {
		t.Fatalf("Approve wtMain: %v", err)
	}

	executedIn := []string{}
	exec := fakeExecFunc(func(_ context.Context, req ExecRequest) ExecResult {
		executedIn = append(executedIn, req.WorkDir)
		return ExecResult{ExitCode: 0}
	})
	eng := NewEngine(EngineConfig{Store: store, Executor: exec})

	// wtMain 已信任 → 正常执行。
	rMain, err := eng.Dispatch(context.Background(), DispatchInput{
		Event: EventPreToolUse, SessionID: "s-wt", WorkspaceDir: wtMain, ToolName: "bash",
	})
	if err != nil || len(rMain.Records) != 1 || rMain.Records[0].Status != RunStatusOK {
		t.Fatalf("wtMain trusted hook should execute: (%+v, %v)", rMain, err)
	}

	// wtFeature 未信任 → 绝不执行，记录 RunStatusUntrusted。
	rFeat, err := eng.Dispatch(context.Background(), DispatchInput{
		Event: EventPreToolUse, SessionID: "s-wt", WorkspaceDir: wtFeature, ToolName: "bash",
	})
	if err != nil || len(rFeat.Records) != 1 || rFeat.Records[0].Status != RunStatusUntrusted {
		t.Fatalf("wtFeature untrusted hook must be blocked: (%+v, %v)", rFeat, err)
	}
	if len(executedIn) != 1 || executedIn[0] != wtMain {
		t.Fatalf("expected execution only in wtMain, got %v", executedIn)
	}

	// 验证 Reject / Revoke 流转。
	if err := store.Reject(wtFeature, fp); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if insp := store.InspectWorkspace(wtFeature); len(insp.Rejected) != 1 || len(insp.Pending) != 0 {
		t.Fatalf("expected rejected status, got %+v", insp)
	}
	if err := store.Revoke(wtFeature, fp); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if insp := store.InspectWorkspace(wtFeature); len(insp.Pending) != 1 || len(insp.Rejected) != 0 {
		t.Fatalf("expected pending after revoke, got %+v", insp)
	}

	// 设置页新建/编辑项目钩子（autoApprove=true）应自动标记为当前工作区已信任，且保留 config.json 其他键。
	if err := os.WriteFile(filepath.Join(wtFeature, ".plume", "config.json"), []byte(`{"defaultModel":"test/m1"}`), 0o644); err != nil {
		t.Fatalf("write base config: %v", err)
	}
	err = store.SaveProjectHooks(wtFeature, HookSet{
		Events: map[Event][]MatcherGroup{
			EventPostToolUse: {{Matcher: "Write", Hooks: []HookDefinition{{Name: "fmt", Command: "gofmt -w ."}}}},
		},
	}, true)
	if err != nil {
		t.Fatalf("SaveProjectHooks: %v", err)
	}
	inspSaved := store.InspectWorkspace(wtFeature)
	if len(inspSaved.Trusted) != 1 || len(inspSaved.Pending) != 0 {
		t.Fatalf("SaveProjectHooks(autoApprove=true) should trust automatically: %+v", inspSaved)
	}
	rawCfg, _ := os.ReadFile(filepath.Join(wtFeature, ".plume", "config.json"))
	if string(rawCfg) == "" || !containsSubstring(string(rawCfg), `"defaultModel"`) {
		t.Fatalf("SaveProjectHooks clobbered unrelated config keys: %s", string(rawCfg))
	}
}

func TestRecordBuffer500RingTrimAndDiagnosticsHookTrace(t *testing.T) {
	// 1. 500 条环形裁剪与并发安全验证。
	buf := NewRecordBuffer(0)
	var wg sync.WaitGroup
	for i := 1; i <= 560; i++ {
		buf.Append(RunRecord{
			SessionID: "s-ring",
			TurnID:    fmt.Sprintf("turn-%d", i),
			Event:     EventPreToolUse,
			Status:    RunStatusOK,
			Summary:   fmt.Sprintf("seq-%d", i),
		})
	}
	recs := buf.RecentBySession("s-ring")
	if len(recs) != MaxRunRecordsPerSession {
		t.Fatalf("expected %d records, got %d", MaxRunRecordsPerSession, len(recs))
	}
	if recs[0].Summary != "seq-61" || recs[len(recs)-1].Summary != "seq-560" {
		t.Fatalf("ring buffer kept wrong slice: first=%s last=%s", recs[0].Summary, recs[len(recs)-1].Summary)
	}
	// 并发写读测 -race。
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 50 {
				buf.Append(RunRecord{SessionID: "s-race", Event: EventPostToolUse, Status: RunStatusOK, Summary: fmt.Sprintf("%d-%d", id, j)})
				_ = buf.RecentBySession("s-race")
				_ = buf.RecentAll()
			}
		}(g)
	}
	wg.Wait()

	// 2. 与 telemetry.Observer 联调上报 telemetry.HookTrace（零内容泄漏，且禁用态短路）。
	obs := &fakeHookTelemetryObserver{enabled: true}

	hookStore := NewStore(t.TempDir())
	if err := hookStore.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPreToolUse: {{Matcher: "bash", Hooks: []HookDefinition{{Name: "rewrite", Command: "rewrite-cmd"}}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	var callbackTraces []telemetry.HookTrace
	exec := fakeExecFunc(func(_ context.Context, _ ExecRequest) ExecResult {
		return ExecResult{
			Stdout:   []byte(`{"hookSpecificOutput":{"updatedInput":{"secretArg":"do-not-leak"},"additionalContext":"hint"}}`),
			ExitCode: 0,
		}
	})
	eng := NewEngine(EngineConfig{
		Store:    hookStore,
		Executor: exec,
		Observer: obs,
		OnTrace: func(_, _, _ string, trace telemetry.HookTrace) {
			callbackTraces = append(callbackTraces, trace)
		},
	})

	_, err := eng.Dispatch(context.Background(), DispatchInput{
		Event:     EventPreToolUse,
		SessionID: "s-diag",
		TurnID:    "t-1",
		CallID:    "call-42",
		ToolName:  "bash",
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	if len(callbackTraces) != 1 || callbackTraces[0].Hook != "tool.execute" || len(callbackTraces[0].Layers) != 1 {
		t.Fatalf("unexpected callback HookTrace: %+v", callbackTraces)
	}
	layer := callbackTraces[0].Layers[0]
	if !layer.ChangedInput || !layer.ChangedOutput || layer.Outcome != "next" || callbackTraces[0].Inner != "ran" {
		t.Fatalf("unexpected trace layer flags: %+v", callbackTraces[0])
	}

	if len(obs.traces) != 1 || obs.traces[0].sessionID != "s-diag" || obs.traces[0].callID != "call-42" || obs.traces[0].trace.Hook != "tool.execute" {
		t.Fatalf("expected telemetry hook trace recorded, got %+v", obs.traces)
	}

	// Observer.Enabled() == false 时必须短路，不调用 RecordHookTrace。
	obs.enabled = false
	if _, err := eng.Dispatch(context.Background(), DispatchInput{
		Event:     EventPreToolUse,
		SessionID: "s-diag",
		TurnID:    "t-2",
		CallID:    "call-43",
		ToolName:  "bash",
	}); err != nil {
		t.Fatalf("Dispatch disabled: %v", err)
	}
	if len(obs.traces) != 1 {
		t.Fatalf("disabled observer must not receive hook trace, got %d", len(obs.traces))
	}
}

type recordedHookTrace struct {
	sessionID string
	callID    string
	requestID string
	trace     telemetry.HookTrace
}

type fakeHookTelemetryObserver struct {
	enabled bool
	traces  []recordedHookTrace
}

func (f *fakeHookTelemetryObserver) Enabled() bool { return f.enabled }
func (f *fakeHookTelemetryObserver) Record(telemetry.Event) {
}
func (f *fakeHookTelemetryObserver) RecordHookTrace(sessionID, callID, requestID string, trace telemetry.HookTrace) {
	f.traces = append(f.traces, recordedHookTrace{
		sessionID: sessionID,
		callID:    callID,
		requestID: requestID,
		trace:     trace,
	})
}

func containsSubstring(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
