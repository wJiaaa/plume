// subagents_test.go 覆盖 8 种角色加载优先级、并发上限 4 + FIFO 推进、resume、世代号防迟到回写、
// 检查点与 yield 校验、agent:// 点路径读取、PromptHook/工具过滤、启动 Reconcile 与并发 -race 验证。
package subagents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
)

type fakeRunner struct {
	mu           sync.Mutex
	nextSeq      int
	created      []CreateChildReq
	started      []StartChildTurnReq
	stopped      []string
	outputs      map[string]string
	todos        map[string]guard.TodoProgress
	failStartFor map[string]error
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{
		outputs:      map[string]string{},
		todos:        map[string]guard.TodoProgress{},
		failStartFor: map[string]error{},
	}
}

func (f *fakeRunner) CreateChildSession(_ context.Context, req CreateChildReq) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextSeq++
	f.created = append(f.created, req)
	return fmt.Sprintf("child-%d", f.nextSeq), nil
}

func (f *fakeRunner) StartChildTurn(_ context.Context, req StartChildTurnReq) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, req)
	if err := f.failStartFor[req.SessionID]; err != nil {
		return err
	}
	return nil
}

func (f *fakeRunner) StopChildSession(sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, sessionID)
}

func (f *fakeRunner) LatestChildOutput(sessionID string) (string, guard.TodoProgress) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.outputs[sessionID], f.todos[sessionID]
}

func (f *fakeRunner) setOutput(sessionID, text string, todo guard.TodoProgress) {
	f.mu.Lock()
	f.outputs[sessionID] = text
	f.todos[sessionID] = todo
	f.mu.Unlock()
}

type fakeTimer struct {
	mu      sync.Mutex
	stopped bool
	fn      func()
}

func (t *fakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (t *fakeTimer) fire() {
	t.mu.Lock()
	stopped, fn := t.stopped, t.fn
	t.mu.Unlock()
	if !stopped && fn != nil {
		fn()
	}
}

func TestRolesBuiltinAndOverridePrecedence(t *testing.T) {
	builtins := BuiltinRoles()
	wantNames := []string{"general", "explore", "review", "verify", "plan", "plan-review", "simple", "reason"}
	if len(builtins) != len(wantNames) {
		t.Fatalf("expected %d builtin roles, got %d", len(wantNames), len(builtins))
	}
	for i, want := range wantNames {
		if builtins[i].Name != want {
			t.Fatalf("builtin[%d] = %q, want %q", i, builtins[i].Name, want)
		}
	}

	homeDir := t.TempDir()
	wsDir := t.TempDir()
	userAgents := filepath.Join(homeDir, ".plume", "agents")
	wsAgents := filepath.Join(wsDir, ".plume", "agents")
	if err := os.MkdirAll(userAgents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsAgents, 0o755); err != nil {
		t.Fatal(err)
	}

	// 用户层覆盖 review 并新增自定义角色 auditor。
	userReview := `---
name: review
description: User custom review
color: violet
tag: URV
model: claude-opus
thinking: high
tools: [read, grep]
yield_mode: strict
output: |
  {"type":"object","required":["verdict"],"properties":{"verdict":{"type":"string"}}}
---
User review instructions.
`
	if err := os.WriteFile(filepath.Join(userAgents, "review.md"), []byte(userReview), 0o644); err != nil {
		t.Fatal(err)
	}
	userCustom := `---
name: auditor
description: Security auditor
color: rose
read_only: true
---
Audit security boundaries.
`
	if err := os.WriteFile(filepath.Join(userAgents, "auditor.md"), []byte(userCustom), 0o644); err != nil {
		t.Fatal(err)
	}

	// 工作区层覆盖 review（必须压过 user 与 builtin）。
	wsReview := `---
name: review
description: Workspace review override
color: amber
tag: WSV
model: gpt-5
thinking: medium
tools:
  - read
  - list
---
Workspace review instructions.
`
	if err := os.WriteFile(filepath.Join(wsAgents, "review.md"), []byte(wsReview), 0o644); err != nil {
		t.Fatal(err)
	}

	roles, sum := LoadRolesWithSummary(wsDir, homeDir)
	if sum.UserCount != 2 || sum.WorkspaceCount != 1 {
		t.Fatalf("unexpected catalog summary: %+v", sum)
	}
	byName := map[string]RoleSpec{}
	for _, r := range roles {
		byName[r.Name] = r
	}
	rev := byName["review"]
	if rev.Source != RoleSourceWorkspace || rev.Model != "gpt-5" || rev.Thinking != "medium" || rev.Color != "amber" || rev.Tag != "WSV" {
		t.Fatalf("workspace must override user/builtin for review: %+v", rev)
	}
	if !slices.Equal(rev.Tools, []string{"read", "list"}) {
		t.Fatalf("unexpected review tools: %+v", rev.Tools)
	}
	if rev.Prompt != "Workspace review instructions." {
		t.Fatalf("unexpected review prompt: %q", rev.Prompt)
	}
	aud, ok := byName["auditor"]
	if !ok || aud.Source != RoleSourceUser || !aud.ReadOnly {
		t.Fatalf("expected user custom auditor role: %+v", aud)
	}

	// 单独测试仅 user 生效时（无 workspace 覆写）保留 strict 与 output schema。
	userOnly := LoadRoles("", homeDir)
	var uRev RoleSpec
	for _, r := range userOnly {
		if r.Name == "review" {
			uRev = r
		}
	}
	if uRev.Source != RoleSourceUser || uRev.YieldMode != guard.YieldStrict || !uRev.HasOutputSchema() {
		t.Fatalf("user review override should keep strict yield schema: %+v", uRev)
	}
}

func TestConcurrencyCap4FIFOAndPinModel(t *testing.T) {
	runner := newFakeRunner()
	tracker := delivery.NewChildTaskTracker()
	reg := NewRegistry(RegistryOptions{
		Store:      NewMemoryStore(),
		ChildTasks: tracker,
		Runner:     runner,
	})
	_ = reg.Store().SetChoice(AgentChoice{Agent: "explore", Model: "claude-haiku", Thinking: "low"})

	var tasks []TaskRecord
	for i := 0; i < 6; i++ {
		rec, err := reg.Dispatch(context.Background(), DispatchRequest{
			ParentID:    "p1",
			IsTopLevel:  true,
			Agent:       "explore",
			Description: fmt.Sprintf("job-%d", i+1),
			Prompt:      fmt.Sprintf("inspect module %d", i+1),
		})
		if err != nil {
			t.Fatalf("dispatch %d failed: %v", i+1, err)
		}
		tasks = append(tasks, rec)
	}

	// 前 4 个运行中且锁定 PinModel=true 与用户选择模型，第 5/6 个处于 FIFO 排队。
	for i := 0; i < 4; i++ {
		got, _ := reg.Store().GetTask(tasks[i].ID)
		if got.State != TaskRunning || !got.PinModel || got.Model != "claude-haiku" || got.Thinking != "low" {
			t.Fatalf("task[%d] expected running with pinned model, got %+v", i, got)
		}
	}
	for i := 4; i < 6; i++ {
		got, _ := reg.Store().GetTask(tasks[i].ID)
		if got.State != TaskQueued {
			t.Fatalf("task[%d] expected queued, got %s", i, got.State)
		}
	}
	if cnt, _ := reg.PendingSummary("p1"); cnt != 6 {
		t.Fatalf("expected 6 pending tasks, got %d", cnt)
	}

	// 完成第 1 个 -> FIFO 推进第 5 个启动，第 6 个仍排队。
	runner.setOutput(tasks[0].SessionID, "done-1", guard.TodoProgress{})
	reg.OnChildTurnFinished(tasks[0].SessionID, "completed", "")

	t5, _ := reg.Store().GetTask(tasks[4].ID)
	t6, _ := reg.Store().GetTask(tasks[5].ID)
	if t5.State != TaskRunning || t6.State != TaskQueued {
		t.Fatalf("expected FIFO promotion: t5=%s t6=%s", t5.State, t6.State)
	}

	// 停止第 2 个 -> FIFO 推进第 6 个启动。
	if _, err := reg.StopTask("p1", tasks[1].ID); err != nil {
		t.Fatalf("StopTask failed: %v", err)
	}
	t2, _ := reg.Store().GetTask(tasks[1].ID)
	t6, _ = reg.Store().GetTask(tasks[5].ID)
	if t2.State != TaskStopped || t2.StopReason != StopAborted || t6.State != TaskRunning {
		t.Fatalf("expected t2 stopped and t6 running: t2=%+v t6=%+v", t2, t6)
	}
}

func TestResumeReusesSessionRoleAndModel(t *testing.T) {
	runner := newFakeRunner()
	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), Runner: runner})
	_ = reg.Store().SetChoice(AgentChoice{Agent: "verify", Model: "sonnet-4", Thinking: "medium"})

	first, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, Agent: "verify", Description: "run tests", Prompt: "run unit tests",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 运行中拒绝 resume。
	if _, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, ResumeID: first.ID, Prompt: "continue",
	}); err == nil {
		t.Fatal("expected error resuming an active task")
	}

	// 结束后 resume 复用原 session/role/model，且不创建新子会话。
	runner.setOutput(first.SessionID, "partial result", guard.TodoProgress{})
	reg.OnChildTurnFinished(first.SessionID, "completed", "")
	createdBefore := len(runner.created)

	resumed, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, ResumeID: first.ID, Prompt: "re-run failed test",
	})
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if len(runner.created) != createdBefore {
		t.Fatalf("resume must reuse child session without creating a new one")
	}
	if resumed.SessionID != first.SessionID || resumed.Agent != "verify" || resumed.Model != "sonnet-4" || resumed.ResumedCount != 1 {
		t.Fatalf("resumed task mismatch: %+v", resumed)
	}
}

func TestParentEpochBlocksLateCallbackAndDeliversViaCollabHub(t *testing.T) {
	var timers []*fakeTimer
	woken := make([]string, 0)
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		AfterFunc: func(_ time.Duration, f func()) delivery.Timer {
			ft := &fakeTimer{fn: f}
			timers = append(timers, ft)
			return ft
		},
		OnWake: func(sessionID string, _ delivery.ReadyKind) {
			woken = append(woken, sessionID)
		},
	})
	runner := newFakeRunner()
	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), CollabHub: hub, Runner: runner})

	// 任务 1 正常完成 -> 经 CollabHub 400ms 聚批送回 <subagent_result>。
	t1, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, Agent: "general", Description: "fix bug", Prompt: "fix it",
	})
	if err != nil {
		t.Fatal(err)
	}
	runner.setOutput(t1.SessionID, "Bug fixed in a.go", guard.TodoProgress{})
	reg.OnChildTurnFinished(t1.SessionID, "completed", "")
	if len(timers) != 1 {
		t.Fatalf("expected 1 coalesce timer, got %d", len(timers))
	}
	timers[0].fire()
	batch, ok := hub.ConsumeBoundary("p1", false, nil, false)
	if !ok || !strings.Contains(batch.Text, "<subagent_result") || !strings.Contains(batch.Text, "Bug fixed in a.go") {
		t.Fatalf("expected <subagent_result> delivered via CollabHub, got ok=%v text=%q", ok, batch.Text)
	}
	if len(woken) != 1 || woken[0] != "p1" {
		t.Fatalf("expected p1 wake callback, got %+v", woken)
	}

	// 任务 2 在父会话停止后才收到迟到完成回调 -> 世代号拦截，不改状态也不送回！
	t2, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, Agent: "general", Description: "late job", Prompt: "work",
	})
	if err != nil {
		t.Fatal(err)
	}
	epochBefore := reg.ParentEpoch("p1")
	reg.OnParentStopped("p1")
	if reg.ParentEpoch("p1") != epochBefore+1 {
		t.Fatalf("expected epoch incremented on OnParentStopped")
	}
	runner.setOutput(t2.SessionID, "stale late output", guard.TodoProgress{})
	reg.OnChildTurnFinished(t2.SessionID, "completed", "")

	got2, _ := reg.Store().GetTask(t2.ID)
	if got2.State != TaskStopped || got2.ResultText != "" {
		t.Fatalf("late callback after parent stop must not overwrite task state/result: %+v", got2)
	}
	if b2, ok2 := hub.ConsumeBoundary("p1", false, nil, false); ok2 || !b2.Empty() {
		t.Fatalf("late callback must not enqueue delivery: %+v", b2)
	}
}

func TestYieldValidationPermissiveStrictAndCheckpointSalvage(t *testing.T) {
	wsDir := t.TempDir()
	agentsDir := filepath.Join(wsDir, ".plume", "agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	permMD := `---
name: reporter
yield_mode: permissive
output: '{"type":"object","required":["summary","score"],"properties":{"summary":{"type":"string","minLength":1},"score":{"type":"integer","minimum":1}}}'
---
Report structured results.
`
	strictMD := `---
name: strict-auditor
yield_mode: strict
output: '{"type":"object","required":["verdict"],"properties":{"verdict":{"type":"string","enum":["pass","fail"]}}}'
---
Audit strictly.
`
	_ = os.WriteFile(filepath.Join(agentsDir, "reporter.md"), []byte(permMD), 0o644)
	_ = os.WriteFile(filepath.Join(agentsDir, "strict-auditor.md"), []byte(strictMD), 0o644)

	runner := newFakeRunner()
	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), Runner: runner})

	// 1. permissive：前 3 次校验失败返回 Retry，第 4 次附带 Warnings 接受并 Terminate。
	tPerm, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, CWD: wsDir, Agent: "reporter", Description: "perm test", Prompt: "go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reg.AllowToolForSession(tPerm.SessionID, "yield") {
		t.Fatal("role with output schema must allow yield")
	}
	badPayload := json.RawMessage(`{"summary":"ok","score":0}`)
	for attempt := 1; attempt <= 3; attempt++ {
		res := reg.SubmitYield(tPerm.SessionID, badPayload)
		if !res.Retry || res.Accepted || res.Terminate {
			t.Fatalf("attempt %d expected retry, got %+v", attempt, res)
		}
	}
	res4 := reg.SubmitYield(tPerm.SessionID, badPayload)
	if !res4.Accepted || !res4.Terminate || len(res4.Warnings) == 0 {
		t.Fatalf("4th attempt in permissive mode expected accepted with warnings, got %+v", res4)
	}

	// 2. strict：前 3 次失败重试，第 4 次直接拒绝并标记 TaskFailed(yield_rejected)。
	tStrict, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, CWD: wsDir, Agent: "strict-auditor", Description: "strict test", Prompt: "go",
	})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		res := reg.SubmitYield(tStrict.SessionID, json.RawMessage(`{"verdict":"maybe"}`))
		if !res.Retry {
			t.Fatalf("strict attempt %d expected retry, got %+v", attempt, res)
		}
	}
	resStrict4 := reg.SubmitYield(tStrict.SessionID, json.RawMessage(`{"verdict":"maybe"}`))
	if !resStrict4.Rejected || !resStrict4.Terminate {
		t.Fatalf("4th strict attempt expected rejected+terminate, got %+v", resStrict4)
	}
	gotStrict, _ := reg.Store().GetTask(tStrict.ID)
	if gotStrict.State != TaskFailed || gotStrict.StopReason != StopYieldRejected {
		t.Fatalf("expected failed(yield_rejected), got %+v", gotStrict)
	}

	// 3. 检查点讨交接阶段（无自定义 output schema 的普通角色在进入 salvage 后自动开放 yield + HANDOFF_SCHEMA）。
	tGen, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, Agent: "general", Description: "long task", Prompt: "do work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if reg.AllowToolForSession(tGen.SessionID, "yield") {
		t.Fatal("general role without output schema should not allow yield before salvage")
	}
	// 首次 max_turns 且无清单 -> ActionNudgeTodos 续跑；第二次仍无清单 -> ActionSalvage（2 步讨交接）。
	runner.setOutput(tGen.SessionID, "", guard.TodoProgress{HasList: false})
	reg.OnChildTurnFinished(tGen.SessionID, "max_turns", "")
	reg.OnChildTurnFinished(tGen.SessionID, "max_turns", "")
	if !reg.AllowToolForSession(tGen.SessionID, "yield") {
		t.Fatal("salvage phase must unlock yield tool with HANDOFF_SCHEMA")
	}
	handoff := json.RawMessage(`{"summary":"Stopped after exploring","status":"partial","remaining":["finish edit"]}`)
	yRes := reg.SubmitYield(tGen.SessionID, handoff)
	if !yRes.Accepted || !yRes.Terminate {
		t.Fatalf("expected valid HANDOFF_SCHEMA yield accepted, got %+v", yRes)
	}
}

func TestAgentResourceDotPathAndToolsAndPromptHook(t *testing.T) {
	runner := newFakeRunner()
	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), Runner: runner})
	tools := reg.Tools()
	if len(tools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(tools))
	}
	// 校验 ToolMeta 与 TopLevelOnly 契约：仅 task 声明 Kind=="delegate"，防止审阅等插件按 delegate 动态发现时误选中控制工具。
	wantKinds := map[string]prompt.ToolKind{
		"task":          ToolKindDelegate,
		"stop_subagent": prompt.ToolKindJob,
		"yield":         "",
	}
	for _, tool := range tools {
		mp, ok := tool.(agent.ToolMetadataProvider)
		if !ok {
			t.Fatalf("tool %s missing ToolMetadataProvider", tool.Definition().Name)
		}
		meta := mp.Meta()
		if meta.Plugin != PluginID || !meta.Builtin || meta.Kind != wantKinds[tool.Definition().Name] {
			t.Fatalf("tool %s unexpected meta: %+v wantKind=%q", tool.Definition().Name, meta, wantKinds[tool.Definition().Name])
		}
	}

	// 通过 task 工具派发并写入结构化 yielded 输出。
	taskTool := tools[0]
	out := taskTool.Execute(context.Background(), &agent.ToolContext{
		SessionID:  "p1",
		CallID:     "call-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: t.TempDir()},
	}, json.RawMessage(`{"description":"audit api","prompt":"check api","subagent_type":"review"}`))
	if out.IsError {
		t.Fatalf("task tool failed: %s", out.Content)
	}
	var det taskToolDetails
	if err := json.Unmarshal(out.Details, &det); err != nil || det.TaskID == "" {
		t.Fatalf("invalid task details: %s (%v)", string(out.Details), err)
	}

	// 写入结构化 JSON 到任务记录用于测试 agent:// 点路径读取。
	rec, _ := reg.Store().GetTask(det.TaskID)
	rec.Yielded = json.RawMessage(`{
		"summary": "Found 2 issues",
		"findings": [
			{"severity": "low", "title": "minor nit", "location": "b.go:12"},
			{"severity": "critical", "title": "race condition", "location": "a.go:42"}
		]
	}`)
	_ = reg.Store().SaveTask(rec)

	// 挂载进真实 resources.Router 测试列举、全文与点路径读取。
	router := resources.NewRouter()
	if err := router.Register(reg.ResourceHandler()); err != nil {
		t.Fatal(err)
	}
	listRes, err := router.Resolve(context.Background(), "agent://", resources.Scope{SessionID: "p1"})
	if err != nil || !strings.Contains(listRes.Content, "agent://"+det.TaskID) {
		t.Fatalf("agent:// listing failed: err=%v content=%q", err, listRes.Content)
	}
	dotRes, err := router.Resolve(context.Background(), "agent://"+det.TaskID+"/findings.1.title", resources.Scope{SessionID: "p1"})
	if err != nil || strings.TrimSpace(dotRes.Content) != `"race condition"` {
		t.Fatalf("agent:// dot-path failed: err=%v content=%q", err, dotRes.Content)
	}
	// 跨父会话隔离：p2 不可读取 p1 的子任务。
	if _, err := reg.ReadResource("p2", "agent://"+det.TaskID); err == nil {
		t.Fatal("expected cross-session resource access denied")
	}
	// 结论优先与发现按严重度排序提取。
	ss, ok := ExtractStructuredSummary(rec.Yielded)
	if !ok || ss.Conclusion != "Found 2 issues" || len(ss.Findings) != 2 || ss.Findings[0].Severity != "critical" {
		t.Fatalf("expected critical finding sorted first: %+v", ss)
	}

	// SessionPromptHook + 工具过滤验证。
	ph := NewPromptHook(reg)
	pStatic := ph.StaticPromptSections(agent.PromptHookContext{SessionID: "p1"})
	pDyn := ph.DynamicPromptSections(agent.PromptHookContext{SessionID: "p1"})
	if len(pStatic) == 0 || !strings.Contains(pStatic[0].Text, "@review") || len(pDyn) == 0 || !strings.Contains(pDyn[0].Text, "In-flight subagents") {
		t.Fatalf("parent prompt sections mismatch: static=%+v dyn=%+v", pStatic, pDyn)
	}
	applied := ph.ApplySections([]prompt.Section{{ID: "identity", Text: "base identity"}}, agent.PromptHookContext{
		SessionID: rec.SessionID, ParentID: "p1", IsChild: true,
	})
	if applied[0].ID != "identity" || !strings.Contains(applied[0].Text, "@review") {
		t.Fatalf("child prompt should replace identity section: %+v", applied)
	}
	if reg.AllowToolForSession(rec.SessionID, "task") || reg.AllowToolForSession(rec.SessionID, "stop_subagent") {
		t.Fatal("subagent must never see task or stop_subagent")
	}
	if !reg.AllowToolForSession(rec.SessionID, "todo_write") || !reg.AllowToolForSession(rec.SessionID, "read") || reg.AllowToolForSession(rec.SessionID, "write") {
		t.Fatal("review child tool filtering mismatch")
	}
	if reg.AllowToolForSession("p1", "yield") || !reg.AllowToolForSession("p1", "task") {
		t.Fatal("top-level session tool filtering mismatch")
	}

	// 父会话 AwaitWatch 连续 4 次只读调用提醒。
	hook := reg.AgentHook()
	var lastOut agent.ToolOutput
	for i := 0; i < 4; i++ {
		lastOut = hook.AfterTool(context.Background(), &agent.ToolContext{SessionID: "p1", IsTopLevel: true}, llm.Content{Name: "read"}, agent.ToolOutput{Content: "ok"})
	}
	if !strings.Contains(lastOut.Content, "Stop polling in a loop") {
		t.Fatalf("expected AwaitWatch nudge on 4th read-only call, got %q", lastOut.Content)
	}
}

func TestStorePersistenceReconcileAndConcurrentRace(t *testing.T) {
	dataDir := t.TempDir()
	st, err := OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	fixedNow := time.UnixMilli(1700000000000)
	st.SetClock(func() time.Time { return fixedNow })

	_ = st.SaveTask(TaskRecord{ID: "t-orphan", ParentID: "dead-parent", SessionID: "dead-child", Agent: "general", State: TaskRunning, Resumable: true})
	_ = st.SaveTask(TaskRecord{ID: "t-live-run", ParentID: "live-parent", SessionID: "live-child", Agent: "explore", State: TaskRunning, Resumable: false})
	_ = st.SaveTask(TaskRecord{ID: "t-live-queued", ParentID: "live-parent", SessionID: "missing-child", Agent: "verify", State: TaskQueued, Resumable: true})
	_ = st.SetChoice(AgentChoice{Agent: "review", Model: "claude-opus", Thinking: "high"})
	_ = st.SetDisabled("simple", true)

	// 模拟进程重启后重新打开持久化 JSON 并执行启动 Reconcile。
	reloaded, err := OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if ch, ok := reloaded.Choice("review"); !ok || ch.Model != "claude-opus" || !reloaded.IsDisabled("simple") {
		t.Fatalf("choices/disabled failed to persist across reload: ch=%+v disabled=%v", ch, reloaded.IsDisabled("simple"))
	}
	rep, err := reloaded.Reconcile(map[string]bool{
		"live-parent": true,
		"live-child":  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.OrphansRemoved != 1 || rep.InterruptedRecovered != 2 || rep.ResumableFixed != 2 {
		t.Fatalf("unexpected reconcile report: %+v", rep)
	}
	if _, ok := reloaded.GetTask("t-orphan"); ok {
		t.Fatal("orphan task should have been removed")
	}
	tRun, _ := reloaded.GetTask("t-live-run")
	if tRun.State != TaskStopped || tRun.StopReason != StopInterrupted || !tRun.Resumable {
		t.Fatalf("t-live-run expected stopped(interrupted) & resumable=true: %+v", tRun)
	}
	tQueued, _ := reloaded.GetTask("t-live-queued")
	if tQueued.State != TaskStopped || tQueued.StopReason != StopInterrupted || tQueued.Resumable {
		t.Fatalf("t-live-queued expected stopped(interrupted) & resumable=false: %+v", tQueued)
	}

	// 并发竞态压测（-race 下验证零数据竞争）。
	runner := newFakeRunner()
	reg := NewRegistry(RegistryOptions{Store: reloaded, Runner: runner})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec, err := reg.Dispatch(context.Background(), DispatchRequest{
				ParentID:    "live-parent",
				IsTopLevel:  true,
				Agent:       "general",
				Description: fmt.Sprintf("race-%d", idx),
				Prompt:      "race test",
			})
			if err != nil {
				return
			}
			_, _ = reg.ReadResource("live-parent", "agent://"+rec.ID)
			if idx%3 == 0 {
				_, _ = reg.StopTask("live-parent", rec.ID)
			} else {
				reg.OnChildTurnFinished(rec.SessionID, "completed", "")
			}
		}(i)
	}
	wg.Wait()
}

func TestComputeTaskMetricsAndStopTruncatedTasks(t *testing.T) {
	now := time.UnixMilli(65_000)
	rec := TaskRecord{
		ID:         "sa-m1",
		ParentID:   "p-1",
		ToolCallID: "tc-1",
		Agent:      "review",
		State:      TaskStopped,
		StopReason: StopInterrupted,
		StartedAt:  10_000,
		FinishedAt: 65_000,
		Yielded:    json.RawMessage(`{"conclusion":"中断前已发现锁倒置","findings":[{"severity":"high","title":"锁顺序冲突","location":"a.go:12"}]}`),
	}
	m := ComputeTaskMetrics(rec, now, 4, true, "")
	if m.Elapsed != 55*time.Second || m.ToolCalls != 4 || !m.Incomplete || m.Reconnecting {
		t.Fatalf("unexpected terminal metrics: %+v", m)
	}
	if sum := FormatTaskMetricsSummary(m, false); !strings.Contains(sum, "55s") || !strings.Contains(sum, "4 次工具") {
		t.Fatalf("unexpected metrics summary: %q", sum)
	}
	if !strings.Contains(m.ReportCopyText, "中断前已发现锁倒置") || !strings.Contains(m.ReportCopyText, "[HIGH] 锁顺序冲突") {
		t.Fatalf("unexpected ReportCopyText: %q", m.ReportCopyText)
	}

	activeRec := rec
	activeRec.State = TaskRunning
	activeRec.StopReason = StopNone
	activeRec.FinishedAt = 0
	mRun := ComputeTaskMetrics(activeRec, now, 2, true, "重试 #2")
	if !mRun.Reconnecting || mRun.Incomplete {
		t.Fatalf("unexpected running metrics: %+v", mRun)
	}
	if sum := FormatTaskMetricsSummary(mRun, false); !strings.Contains(sum, "重试 #2") {
		t.Fatalf("expected reconnect note in summary, got %q", sum)
	}
}
