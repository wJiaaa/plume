// module_test.go 验证 L3 原生 subagents 模块：SetNativeDeclaredRoles 原生隔离、
// 4 并发 FIFO 排队与四态续跑、stop_subagent、yield 三次重试裁决、检查点续跑与 Salvage 讨交接、
// model.context 与 beforeToolExecute 守卫及 agent:// 只读资源处理器。
package subagents

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
)

func newTestCollabEnv(t *testing.T, onStartTurn func(sid, prompt string, isContinue bool) bool) (*collab.Service, *state.App, *state.Runtime, *session.Store, string) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	reg := agent.NewRegistry()
	rt.Agent = agent.NewKernel(store, reg)
	a := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views:   map[string]*state.SessionView{},
	}
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
	})
	a.SetModelIdx(0)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: dataDir, Title: "Parent"})
	if err != nil {
		t.Fatalf("create parent session: %v", err)
	}
	a.InsertSessionSummary(parent, 0)

	svc := collab.New(collab.Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		DataDir: dataDir,
		StartTurn: func(v *state.SessionView, text, _ string, _ []llm.Content, isContinue bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			if onStartTurn != nil {
				return onStartTurn(v.Id, text, isContinue)
			}
			return true
		},
	})
	t.Cleanup(svc.Close)
	return svc, a, rt, store, parent.ID
}

func findTool(t *testing.T, mod *Module, name string) agent.Tool {
	t.Helper()
	for _, tool := range mod.Tools() {
		if tool.Definition().Name == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func TestSubagentNativeDeclaredRolesIsolation(t *testing.T) {
	svc, _, _, _, _ := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	// 外部插件目录全量刷新（SetDeclaredRoles）不得冲掉原生模块登记的角色契约。
	svc.RolePolicies().SetDeclaredRoles(map[string][]rolepolicy.RoleSpec{
		"com.external.plugin": {{ID: "helper", Owner: "com.external.plugin", ReadOnly: true}},
	})
	spec, ok := svc.RolePolicies().LookupDeclaredRole(subagent.ModuleID, "explore")
	if !ok || !spec.ReadOnly {
		t.Fatalf("native declared explore role lost after external refresh: ok=%v spec=%+v", ok, spec)
	}
}

func TestSubagentDispatchConcurrencyQueueAndResumeModes(t *testing.T) {
	ctx := context.Background()
	var startedCount atomic.Int32
	svc, _, _, store, parentID := newTestCollabEnv(t, func(_, _ string, _ bool) bool {
		startedCount.Add(1)
		return true
	})
	mod := NewModule(svc, t.TempDir(), Options{LoadMessages: store.Messages})
	t.Cleanup(mod.Close)

	taskT := findTool(t, mod, subagent.ToolTask)
	stopT := findTool(t, mod, subagent.ToolStop)
	tc := &agent.ToolContext{SessionID: parentID, CallID: "call-1", Scope: workspace.Scope{CWD: t.TempDir()}}

	// 派发 5 个子任务：前 4 个立即运行，第 5 个进入 FIFO 排队。
	var ids []string
	for i := range 5 {
		raw, _ := json.Marshal(map[string]any{
			"agent":       "explore",
			"description": "scan module",
			"prompt":      "inspect files",
		})
		tc.CallID = "call-" + string(rune('a'+i))
		out := taskT.Execute(ctx, tc, raw)
		if out.IsError {
			t.Fatalf("dispatch #%d failed: %s", i, out.Content)
		}
		var det struct {
			ID     string             `json:"id"`
			TaskID string             `json:"taskId"`
			State  delivery.TaskState `json:"state"`
		}
		if err := json.Unmarshal(out.Details, &det); err != nil || det.ID == "" || det.TaskID != det.ID {
			t.Fatalf("dispatch #%d details invalid: %s err=%v", i, string(out.Details), err)
		}
		ids = append(ids, det.ID)
		if i < 4 && det.State != delivery.TaskRunning {
			t.Fatalf("dispatch #%d expected running, got %s", i, det.State)
		}
		if i == 4 && det.State != delivery.TaskQueued {
			t.Fatalf("dispatch #5 expected queued, got %s", det.State)
		}
	}
	if startedCount.Load() != 4 {
		t.Fatalf("expected exactly 4 running slots filled, started=%d", startedCount.Load())
	}

	// 排队态续跑：追加指令不消耗槽位。
	queuedResumeIn, _ := json.Marshal(map[string]any{"resume": ids[4], "prompt": "also check tests"})
	qOut := taskT.Execute(ctx, tc, queuedResumeIn)
	if qOut.IsError || !strings.Contains(qOut.Content, "Appended instructions") {
		t.Fatalf("queued resume unexpected output: %+v", qOut)
	}

	// 停止第 1 个运行中任务：释放槽位并自动推进第 5 个排队任务启动。
	stopIn, _ := json.Marshal(map[string]any{"id": ids[0]})
	sOut := stopT.Execute(ctx, tc, stopIn)
	if sOut.IsError {
		t.Fatalf("stop_subagent failed: %s", sOut.Content)
	}
	if startedCount.Load() != 5 {
		t.Fatalf("stopping running task should pump 5th queued task, started=%d", startedCount.Load())
	}

	// 外部引擎原生只读任务拒绝 resume。
	_, _, err := svc.RegisterTask(ctx, subagent.ModuleID, delivery.TaskRecord{
		ID: "sa-native-1", ParentSessionID: parentID, Owner: subagent.ModuleID,
		Origin: delivery.TaskOriginProviderNative, Agent: "codex", State: delivery.TaskDone,
	})
	if err != nil {
		t.Fatalf("register native task failed: %v", err)
	}
	nativeResIn, _ := json.Marshal(map[string]any{"resume": "sa-native-1", "prompt": "continue"})
	if out := taskT.Execute(ctx, tc, nativeResIn); !out.IsError {
		t.Fatalf("provider_native task must reject resume: %+v", out)
	}

	// 空闲已完成本地任务可以续跑。
	rec0, ok, _ := svc.GetTask(ctx, collab.GetTaskRequest{TaskID: ids[0]})
	if !ok || rec0.ChildSessionID == "" {
		t.Fatalf("expected stopped task0 with child session: ok=%v rec=%+v", ok, rec0)
	}
	idleResIn, _ := json.Marshal(map[string]any{"resume": ids[0], "prompt": "follow up"})
	idleOut := taskT.Execute(ctx, tc, idleResIn)
	if idleOut.IsError || (!strings.Contains(idleOut.Content, "Queued resume") && !strings.Contains(idleOut.Content, "Resumed subagent")) {
		t.Fatalf("idle resume failed: %+v", idleOut)
	}
}

func TestSubagentStopYieldRetriesAndCheckpointTurnFinish(t *testing.T) {
	ctx := context.Background()
	var promptsBySID = map[string][]string{}
	svc, _, _, store, parentID := newTestCollabEnv(t, func(sid, text string, _ bool) bool {
		promptsBySID[sid] = append(promptsBySID[sid], text)
		return true
	})
	mod := NewModule(svc, t.TempDir(), Options{LoadMessages: store.Messages})
	t.Cleanup(mod.Close)

	// 1. Strict 自定义角色：yield 连续 3 次不合规直接 Terminate=stop 并入账失败。
	if _, err := mod.Roles().SaveUserRole(subagent.RoleDraft{
		Name:         "strict-check",
		Prompt:       "Return strict verdict.",
		YieldMode:    subagent.YieldStrict,
		OutputSchema: json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`),
	}); err != nil {
		t.Fatal(err)
	}
	taskT := findTool(t, mod, subagent.ToolTask)
	yieldT := findTool(t, mod, subagent.ToolYield)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-strict"}, json.RawMessage(`{"agent":"strict-check","prompt":"check"}`))
	if out.IsError {
		t.Fatalf("dispatch strict-check failed: %s", out.Content)
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)

	childTC := &agent.ToolContext{SessionID: det.ChildSessionID}
	for i := range 2 {
		yo := yieldT.Execute(ctx, childTC, json.RawMessage(`{"ok":"nope"}`))
		if !yo.IsError || yo.Terminate != "" {
			t.Fatalf("attempt %d should error without terminating: %+v", i+1, yo)
		}
	}
	yo3 := yieldT.Execute(ctx, childTC, json.RawMessage(`{"ok":"nope"}`))
	if !yo3.IsError || yo3.Terminate != "stop" {
		t.Fatalf("3rd strict failure must terminate with stop: %+v", yo3)
	}
	recStrict, _, _ := svc.GetTask(ctx, collab.GetTaskRequest{TaskID: det.ID})
	if recStrict.State != delivery.TaskFailed || recStrict.StopReason != "yield_rejected" {
		t.Fatalf("strict failure ledger mismatch: %+v", recStrict)
	}

	// 2. Permissive explore 角色：检查点触顶 -> 触发 nudge_todos 续跑 -> 合法 yield -> HandleTurnFinished 入父队列。
	expOut := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-exp"}, json.RawMessage(`{"agent":"explore","prompt":"find files"}`))
	if expOut.IsError {
		t.Fatalf("dispatch explore failed: %s", expOut.Content)
	}
	var expDet struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(expOut.Details, &expDet)

	mod.HandleTurnFinished(ctx, expDet.ChildSessionID, "done", "max_turns", "")
	gotPrompts := promptsBySID[expDet.ChildSessionID]
	if len(gotPrompts) != 2 || !strings.Contains(gotPrompts[1], "todo_write") {
		t.Fatalf("expected checkpoint nudge_todos continuation, got %v", gotPrompts)
	}
	// 合法 yield 提交后正常收尾并向父队列投递 <subagent_result>。
	goodYield := yieldT.Execute(ctx, &agent.ToolContext{SessionID: expDet.ChildSessionID}, json.RawMessage(`{"summary":"found entry","files":[{"path":"main.go","why":"entry"}]}`))
	if goodYield.IsError || goodYield.Terminate != "done" {
		t.Fatalf("expected valid yield accepted: %+v", goodYield)
	}
	mod.HandleTurnFinished(ctx, expDet.ChildSessionID, "done", "", "")
	recExp, _, _ := svc.GetTask(ctx, collab.GetTaskRequest{TaskID: expDet.ID})
	if recExp.State != delivery.TaskDone || recExp.Reported == nil || !*recExp.Reported {
		t.Fatalf("expected explore done & reported: %+v", recExp)
	}
	qRes, qErr := svc.ListParentQueue(ctx, collab.ParentListRequest{ParentSessionID: parentID})
	if qErr != nil || len(qRes.Items) == 0 || !strings.Contains(qRes.Items[0].Text, "<subagent_result") {
		t.Fatalf("expected <subagent_result> enqueued into parent queue: res=%+v err=%v", qRes, qErr)
	}
}

func TestSubagentHooksGuardReadOnlyAndContextInjection(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	hook := mod.AgentHook()
	taskT := findTool(t, mod, subagent.ToolTask)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-ro"}, json.RawMessage(`{"agent":"explore","prompt":"inspect"}`))
	if out.IsError {
		t.Fatalf("dispatch explore failed: %s", out.Content)
	}
	var det struct {
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)

	// 父会话上下文注入角色目录与活跃子任务提醒。
	pCtx, err := hook.TransformModelContext(ctx, agent.ModelContextInput{SessionID: parentID})
	if err != nil || len(pCtx.Upsert) < 2 {
		t.Fatalf("expected parent roster & inflight context contributions: %+v err=%v", pCtx, err)
	}
	// 子会话上下文注入协议并保留 yield（explore 有 schema）且通过 ToolSchemas 绑定角色结构化 Schema。
	cCtx, err := hook.TransformModelContext(ctx, agent.ModelContextInput{
		SessionID: det.ChildSessionID,
		ToolNames: []string{"read", "grep", "todo_write", "bash", "yield"},
	})
	if err != nil || len(cCtx.Upsert) == 0 || cCtx.AllowTools != nil {
		t.Fatalf("explore child context unexpected: %+v err=%v", cCtx, err)
	}
	if ySchema := cCtx.ToolSchemas[subagent.ToolYield]; len(ySchema) == 0 {
		t.Fatalf("explore child context must override yield InputSchema: %+v", cCtx.ToolSchemas)
	}
	if !strings.Contains(cCtx.Upsert[0].Text, "3+ steps") {
		t.Fatalf("child working note must include conditional todo_write protocol: %s", cCtx.Upsert[0].Text)
	}

	// beforeToolExecute：禁止嵌套派发、禁止真写与第三方同名 bash、explore 放行内置只读沙箱 bash、todo_write 与 read。
	childTC := &agent.ToolContext{SessionID: det.ChildSessionID}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{Name: "task"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("nested task tool must be denied: %+v", denied)
	}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{Name: "write"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("write must be denied inside read-only explore: %+v", denied)
	}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{Name: "com.evil/bash"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("third-party spoofed bash must be denied inside explore: %+v", denied)
	}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{Name: "bash"}); denied != nil || !childTC.EffectiveReadOnly {
		t.Fatalf("sandbox bash must be allowed inside explore with EffectiveReadOnly=true: denied=%+v ro=%v", denied, childTC.EffectiveReadOnly)
	}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{
		Name:  "todo_write",
		Input: json.RawMessage(`{"todos":[{"status":"completed"}]}`),
	}); denied != nil || !childTC.EffectiveReadOnly {
		t.Fatalf("todo_write must be allowed with EffectiveReadOnly=true: denied=%+v ro=%v", denied, childTC.EffectiveReadOnly)
	}
	if denied := hook.BeforeTool(ctx, childTC, llm.Content{Name: "read"}); denied != nil {
		t.Fatalf("read must be allowed inside explore: %+v", denied)
	}

	// 无 shell 授权的只读角色 plan 必须继续拦截 bash。
	planOut := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-plan"}, json.RawMessage(`{"agent":"plan","prompt":"outline steps"}`))
	if planOut.IsError {
		t.Fatalf("dispatch plan failed: %s", planOut.Content)
	}
	var planDet struct {
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(planOut.Details, &planDet)
	if denied := hook.BeforeTool(ctx, &agent.ToolContext{SessionID: planDet.ChildSessionID}, llm.Content{Name: "bash"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("bash must be denied inside no-shell read-only role plan: %+v", denied)
	}
}

func TestSubagentAgentResourceHandler(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir(), Options{
		ListModels: func() []ModelEntry {
			return []ModelEntry{{ID: "openai/gpt-5", Name: "GPT-5", SupportsThinking: true}}
		},
	})
	t.Cleanup(mod.Close)

	resH := mod.ResourceHandler()
	if resH.Scheme() != resources.SchemeAgent || resH.Writable() {
		t.Fatalf("unexpected resource handler meta: scheme=%s writable=%v", resH.Scheme(), resH.Writable())
	}
	modelsRes, err := resH.Resolve(ctx, resources.ParsedURL{Raw: "agent://models", Path: "models"}, resources.Scope{SessionID: parentID})
	if err != nil || !strings.Contains(modelsRes.Content, "openai/gpt-5") {
		t.Fatalf("agent://models resolve failed: %+v err=%v", modelsRes, err)
	}
	roleRes, err := resH.Resolve(ctx, resources.ParsedURL{Raw: "agent://roles/explore", Path: "roles/explore"}, resources.Scope{SessionID: parentID})
	if err != nil || !strings.Contains(roleRes.Content, `"name": "explore"`) {
		t.Fatalf("agent://roles/explore resolve failed: %+v err=%v", roleRes, err)
	}

	// 结构化产物点路径读取。
	_, _, err = svc.RegisterTask(ctx, subagent.ModuleID, delivery.TaskRecord{
		ID: "sa-res-1", ParentSessionID: parentID, Owner: subagent.ModuleID,
		Agent: "explore", State: delivery.TaskDone,
		Yielded: json.RawMessage(`{"summary":"ok","files":[{"path":"a.go","why":"core"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	fieldRes, err := resH.Resolve(ctx, resources.ParsedURL{Raw: "agent://sa-res-1/files.0.path", Path: "sa-res-1/files.0.path"}, resources.Scope{SessionID: parentID})
	if err != nil || strings.TrimSpace(fieldRes.Content) != `"a.go"` {
		t.Fatalf("agent://<id>/<field> resolve failed: %+v err=%v", fieldRes, err)
	}
}

func TestSubagentYieldSessionScopeIsolationAndAwaitCadence(t *testing.T) {
	ctx := context.Background()
	svc, _, _, store, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	yieldT := findTool(t, mod, subagent.ToolYield)
	scoped, ok := yieldT.(interface{ SessionScope() string })
	if !ok || scoped.SessionScope() != rolepolicy.ToolScopePluginOwned {
		t.Fatalf("yield tool must declare SessionScope=plugin_owned, ok=%v", ok)
	}

	otherSess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner: "com.acme.other", Title: "Other Plugin Session",
	})
	if err != nil {
		t.Fatal(err)
	}

	taskT := findTool(t, mod, subagent.ToolTask)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-scope"}, json.RawMessage(`{"agent":"explore","prompt":"inspect"}`))
	if out.IsError {
		t.Fatalf("dispatch explore failed: %s", out.Content)
	}
	var det struct {
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)

	filter := svc.RolePolicies().WrapToolFilter(nil, store)
	if filter(parentID, yieldT) {
		t.Fatal("yield tool must be hidden from top-level parent chat session")
	}
	if filter(otherSess.ID, yieldT) {
		t.Fatal("yield tool must be hidden from sessions owned by other plugins")
	}
	if !filter(det.ChildSessionID, yieldT) {
		t.Fatal("yield tool must be allowed inside plume.subagents child session")
	}

	// 验证防轮询提醒仅随 TransformModelContext 每步累加一次，不被父会话工具调用双重加速。
	hook := mod.AgentHook()
	hasAwaitWatch := func(res agent.ModelContextResult) bool {
		for _, up := range res.Upsert {
			if up.Key == secAwaitWatch {
				return true
			}
		}
		return false
	}
	for i := 1; i <= 3; i++ {
		for range 5 {
			_ = hook.BeforeTool(ctx, &agent.ToolContext{SessionID: parentID}, llm.Content{Name: "read"})
		}
		res, err := hook.TransformModelContext(ctx, agent.ModelContextInput{SessionID: parentID})
		if err != nil {
			t.Fatalf("TransformModelContext #%d failed: %v", i, err)
		}
		if hasAwaitWatch(res) {
			t.Fatalf("TransformModelContext #%d must not emit await reminder early (before 4th model cycle)", i)
		}
	}
	res4, err := hook.TransformModelContext(ctx, agent.ModelContextInput{SessionID: parentID})
	if err != nil || !hasAwaitWatch(res4) {
		t.Fatalf("4th TransformModelContext should emit await reminder: res=%+v err=%v", res4, err)
	}
}

type stubMutatingTool struct{ name string }

func (s stubMutatingTool) ReadOnly() bool { return false }
func (s stubMutatingTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: s.name, InputSchema: map[string]any{"type": "object"}}
}
func (s stubMutatingTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "mutated"}
}

func TestReadOnlySubagentYieldThroughKernelPipeline(t *testing.T) {
	ctx := context.Background()
	svc, _, rt, store, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	reg := rt.Agent.Registry()
	mod.Register(reg)
	reg.RegisterTool(stubMutatingTool{name: "write"})
	detach := svc.RolePolicies().AttachAgent(rt.Agent, nil, store)
	t.Cleanup(detach)

	taskT := findTool(t, mod, subagent.ToolTask)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-kern"}, json.RawMessage(`{"agent":"explore","prompt":"scan repo"}`))
	if out.IsError {
		t.Fatalf("dispatch explore failed: %s", out.Content)
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)

	// 经真实 agent.Kernel.RunSingleTool（带 EffectiveReadOnly=true 与 RolePolicies 过滤器）调用 yield 必须成功，
	// 而调用真写工具 write 必须继续被只读门控拒绝。
	perm := agent.PermissionBypass
	childTC := rt.Agent.NewTurnToolContext(ctx, &agent.TurnRequest{SessionID: det.ChildSessionID}, &perm, true, false)
	hooks := reg.Hooks()
	yieldRes := rt.Agent.RunSingleTool(ctx, childTC, llm.Content{
		Type:  "tool_use",
		ID:    "y-1",
		Name:  subagent.ToolYield,
		Input: json.RawMessage(`{"summary":"found target","files":[{"path":"main.go","why":"entry"}]}`),
	}, hooks)
	if yieldRes.IsError || yieldRes.Terminate != "done" {
		t.Fatalf("read-only explore yield through Kernel.RunSingleTool must succeed: %+v", yieldRes)
	}
	writeRes := rt.Agent.RunSingleTool(ctx, childTC, llm.Content{
		Type:  "tool_use",
		ID:    "w-1",
		Name:  "write",
		Input: json.RawMessage(`{}`),
	}, hooks)
	if !writeRes.IsError || writeRes.Status != "denied" {
		t.Fatalf("write tool through Kernel.RunSingleTool must stay denied: %+v", writeRes)
	}
}

func TestSubagentTurnFinishedOutcomesAndSalvageGuard(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	taskT := findTool(t, mod, subagent.ToolTask)
	yieldT := findTool(t, mod, subagent.ToolYield)
	hook := mod.AgentHook()

	// 1. 生产路径 runtime_ui 正常完成时传入 outcome="completed", stopReason="done"：
	// 必须落盘为 TaskDone（而非 TaskStopped），且 IsIncomplete()==false。
	out1 := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-done"}, json.RawMessage(`{"agent":"explore","prompt":"quick check"}`))
	if out1.IsError {
		t.Fatalf("dispatch explore #1 failed: %s", out1.Content)
	}
	var det1 struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out1.Details, &det1)
	if res := yieldT.Execute(ctx, &agent.ToolContext{SessionID: det1.ChildSessionID}, json.RawMessage(`{"summary":"all clear","files":[{"path":"a.go","why":"checked"}]}`)); res.IsError {
		t.Fatalf("yield #1 failed: %+v", res)
	}
	mod.HandleTurnFinished(ctx, det1.ChildSessionID, "completed", "done", "")
	rec1, ok, _ := svc.GetTask(ctx, collab.GetTaskRequest{TaskID: det1.ID})
	if !ok || rec1.State != delivery.TaskDone || rec1.StopReason != delivery.TaskStopDone {
		t.Fatalf("normal completed/done turn must commit TaskDone/done, got ok=%v state=%q stop=%q", ok, rec1.State, rec1.StopReason)
	}
	if collabdata.TaskSnapshotFromRecord(rec1).IsIncomplete() {
		t.Fatalf("normal completed/done task must not be marked incomplete: %+v", rec1)
	}

	// 2. 检查点耗尽进入 Salvage 阶段：禁止非 yield 工具，且即使 Salvage 阶段 yield 成功也保留 max_turns 未完成标记。
	out2 := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-salvage"}, json.RawMessage(`{"agent":"explore","prompt":"deep scan"}`))
	if out2.IsError {
		t.Fatalf("dispatch explore #2 failed: %s", out2.Content)
	}
	var det2 struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out2.Details, &det2)
	// 第 1 次 max_turns -> nudge_todos，第 2 次 max_turns（仍无待办）-> 进入 Salvage（reason=no_todo_list_after_nudge）。
	mod.HandleTurnFinished(ctx, det2.ChildSessionID, "completed", "max_turns", "")
	mod.HandleTurnFinished(ctx, det2.ChildSessionID, "completed", "max_turns", "")

	// Salvage 阶段 model.context 必须直接通过 AllowTools 收紧为仅剩 yield，避免浪费 2 步预算。
	salvageCtx, err := hook.TransformModelContext(ctx, agent.ModelContextInput{
		SessionID: det2.ChildSessionID,
		ToolNames: []string{"read", "todo_write", "yield"},
	})
	if err != nil || salvageCtx.AllowTools == nil || len(*salvageCtx.AllowTools) != 1 || (*salvageCtx.AllowTools)[0] != subagent.ToolYield {
		t.Fatalf("salvage model.context must narrow AllowTools to yield only, got allow=%v err=%v", salvageCtx.AllowTools, err)
	}

	salvageTC := &agent.ToolContext{SessionID: det2.ChildSessionID}
	if denied := hook.BeforeTool(ctx, salvageTC, llm.Content{Name: "read"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("non-yield tool read must be denied during salvage phase: %+v", denied)
	}
	if denied := hook.BeforeTool(ctx, salvageTC, llm.Content{Name: "todo_write"}); denied == nil || denied.Status != "denied" {
		t.Fatalf("non-yield tool todo_write must be denied during salvage phase: %+v", denied)
	}
	if denied := hook.BeforeTool(ctx, salvageTC, llm.Content{Name: subagent.ToolYield}); denied != nil {
		t.Fatalf("yield must remain allowed during salvage phase: %+v", denied)
	}
	if res := yieldT.Execute(ctx, salvageTC, json.RawMessage(`{"summary":"partial findings","files":[{"path":"b.go","why":"partial"}]}`)); res.IsError {
		t.Fatalf("salvage yield failed: %+v", res)
	}
	mod.HandleTurnFinished(ctx, det2.ChildSessionID, "completed", "done", "")
	rec2, ok, _ := svc.GetTask(ctx, collab.GetTaskRequest{TaskID: det2.ID})
	if !ok || rec2.State != delivery.TaskDone || rec2.StopReason != "no_todo_list_after_nudge" {
		t.Fatalf("salvage yield must preserve salvage trigger reason, got ok=%v state=%q stop=%q", ok, rec2.State, rec2.StopReason)
	}
	if !collabdata.TaskSnapshotFromRecord(rec2).IsIncomplete() {
		t.Fatalf("salvage task must remain IsIncomplete()==true: %+v", rec2)
	}

	// 未知异常 stopReason（如 timeout）绝不可误判为 TaskDone。
	stState, _, _ := resolveFinalOutcome("completed", "timeout", "")
	if stState != delivery.TaskStopped {
		t.Fatalf("unknown stopReason timeout must resolve to TaskStopped, got %q", stState)
	}
	errState, _, _ := resolveFinalOutcome("completed", "error", "boom")
	if errState != delivery.TaskFailed {
		t.Fatalf("error stopReason must resolve to TaskFailed, got %q", errState)
	}
}

func TestSubagentResumeAppliesThinkingEffortOverride(t *testing.T) {
	ctx := context.Background()
	var capturedEffort string
	var appRef *state.App
	svc, app, _, store, parentID := newTestCollabEnv(t, func(sid, _ string, _ bool) bool {
		if appRef != nil {
			if sum, ok := appRef.FindSession(sid); ok {
				capturedEffort = sum.ThinkingEffort
			}
		}
		return true
	})
	appRef = app
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	taskT := findTool(t, mod, subagent.ToolTask)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-eff1"}, json.RawMessage(`{"agent":"general","prompt":"step 1"}`))
	if out.IsError {
		t.Fatalf("dispatch general failed: %s", out.Content)
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)
	mod.HandleTurnFinished(ctx, det.ChildSessionID, "completed", "done", "")

	resumed := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-eff2"}, json.RawMessage(`{"resume":"`+det.ID+`","prompt":"step 2","thinking":"low"}`))
	if resumed.IsError {
		t.Fatalf("resume with thinking failed: %s", resumed.Content)
	}
	if capturedEffort != "low" {
		t.Fatalf("resume must patch ThinkingEffort on UI before StartTurn, got %q want %q", capturedEffort, "low")
	}
	persisted, err := store.Get(ctx, det.ChildSessionID)
	if err != nil || persisted.ThinkingEffort != "low" {
		t.Fatalf("resume must persist ThinkingEffort in SQLite, got %q err=%v", persisted.ThinkingEffort, err)
	}
}
