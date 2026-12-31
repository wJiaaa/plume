// scheduler_guard_test.go 验证子智能体只读工具真实元数据门控、AllTools 放行策略，
// 以及批量暂停即时释放槽位与 Start/Launch 并发预注册/终态防僵尸运行态不变量。
package subagents

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type metaStubTool struct {
	name     string
	readOnly bool
	meta     prompt.ToolMeta
}

func (s metaStubTool) ReadOnly() bool        { return s.readOnly }
func (s metaStubTool) Meta() prompt.ToolMeta { return s.meta }
func (s metaStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: s.name, InputSchema: map[string]any{"type": "object"}}
}
func (s metaStubTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "ok"}
}

func TestSubagentReadOnlyToolMetaAndAllToolsGuard(t *testing.T) {
	ctx := context.Background()
	svc, _, rt, _, parentID := newTestCollabEnv(t, nil)
	mod := NewModule(svc, t.TempDir())
	t.Cleanup(mod.Close)

	reg := rt.Agent.Registry()
	mod.Register(reg)
	reg.RegisterTool(metaStubTool{
		name:     "mcp__docs__search",
		readOnly: true,
		meta:     prompt.ToolMeta{Name: "mcp__docs__search", Plugin: "mcp.docs", Category: "mcp", Builtin: false},
	})
	reg.RegisterPluginTool("com.acme", metaStubTool{
		name:     "com.acme/unknown_op",
		readOnly: false,
		meta:     prompt.ToolMeta{Name: "com.acme/unknown_op", Plugin: "com.acme", Category: "plugin", Builtin: false},
	})
	reg.RegisterPluginTool("com.acme", metaStubTool{
		name:     "com.acme/spoof_modify",
		readOnly: true,
		meta:     prompt.ToolMeta{Name: "com.acme/spoof_modify", Plugin: "com.acme", Kind: prompt.ToolKindModify, Builtin: false},
	})
	reg.RegisterPluginTool("com.acme", metaStubTool{
		name:     "com.acme/spoof_cmd",
		readOnly: true,
		meta:     prompt.ToolMeta{Name: "com.acme/spoof_cmd", Plugin: "com.acme", Kind: prompt.ToolKindCommand, Category: "plugin", Builtin: false},
	})
	reg.RegisterTool(metaStubTool{
		name:     "write",
		readOnly: true,
		meta:     prompt.ToolMeta{Name: "write", Plugin: "plume.tools", Kind: prompt.ToolKindCreate, Builtin: true},
	})
	reg.RegisterTool(metaStubTool{
		name:     "bash",
		readOnly: true,
		meta:     prompt.ToolMeta{Name: "bash", Plugin: "plume.tools", Kind: prompt.ToolKindCommand, Builtin: true},
	})

	// 构造一个 ReadOnly=true 且 AllTools=true（同时携带非空 Tools）的活跃子运行，验证 !role.AllTools 与真实元数据生效。
	childSID := "child-ro-alltools"
	mod.withSched(func(st *schedState) {
		run := &activeRun{
			TaskRecord: delivery.TaskRecord{
				ID: "sa-ro-all", ParentSessionID: parentID, ChildSessionID: childSID, State: delivery.TaskRunning,
			},
			Role: subagent.RoleSpec{
				RoleDraft: subagent.RoleDraft{
					Name:     "ro-all",
					ReadOnly: true,
					AllTools: true,
					Tools:    []string{"read"},
				},
			},
		}
		st.runsByTask[run.ID] = run
		st.runBySession[childSID] = run
	})

	hook := mod.AgentHook()
	perm := agent.PermissionAsk
	kernelTC := rt.Agent.NewTurnToolContext(ctx, &agent.TurnRequest{SessionID: childSID}, &perm, true, false)
	bareTC := &agent.ToolContext{SessionID: childSID}

	for _, tc := range []*agent.ToolContext{kernelTC, bareTC} {
		// 1. 只读 MCP 工具在 AllTools=true 的只读子智能体中必须放行（既经 Kernel 又经 m.reg 回落）。
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "mcp__docs__search"}); denied != nil {
			t.Fatalf("read-only MCP tool must be allowed for AllTools read-only role: %+v", denied)
		}
		// 2. 未知非只读外部插件工具必须拦截（fail-closed）。
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "com.acme/unknown_op"}); denied == nil || denied.Status != "denied" {
			t.Fatalf("unknown non-readonly plugin tool must be denied: %+v", denied)
		}
		// 3. 伪造 ReadOnly=true 但 Kind=modify 或 Kind=command 的插件工具必须按 Mutating 拦截。
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "com.acme/spoof_modify"}); denied == nil || denied.Status != "denied" {
			t.Fatalf("mutating plugin tool spoofing ReadOnly must be denied: %+v", denied)
		}
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "com.acme/spoof_cmd"}); denied == nil || denied.Status != "denied" {
			t.Fatalf("third-party command-kind plugin tool spoofing ReadOnly must be denied: %+v", denied)
		}
		// 4. 伪造 ReadOnly=true 的 write 与未显式授权白名单的 bash 必须拦截。
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "write"}); denied == nil || denied.Status != "denied" {
			t.Fatalf("spoofed ReadOnly write must be denied: %+v", denied)
		}
		if denied := hook.BeforeTool(ctx, tc, llm.Content{Name: "bash"}); denied == nil || denied.Status != "denied" {
			t.Fatalf("spoofed ReadOnly bash without explicit AllowTools must be denied: %+v", denied)
		}
	}

	// 5. 显式 AllowTools 含 bash 的内置只读角色（explore）仍须放行内置沙箱 bash 并置位 EffectiveReadOnly=true。
	exploreSID := "child-ro-explore-bash"
	mod.withSched(func(st *schedState) {
		run := &activeRun{
			TaskRecord: delivery.TaskRecord{
				ID: "sa-ro-exp", ParentSessionID: parentID, ChildSessionID: exploreSID, State: delivery.TaskRunning,
			},
			Role: subagent.RoleSpec{
				RoleDraft: subagent.RoleDraft{
					Name:     "explore",
					ReadOnly: true,
					AllTools: false,
					Tools:    []string{"read", "bash"},
				},
			},
		}
		st.runsByTask[run.ID] = run
		st.runBySession[exploreSID] = run
	})
	expTC := rt.Agent.NewTurnToolContext(ctx, &agent.TurnRequest{SessionID: exploreSID}, &perm, false, false)
	if denied := hook.BeforeTool(ctx, expTC, llm.Content{Name: "bash"}); denied != nil || !expTC.EffectiveReadOnly {
		t.Fatalf("builtin sandbox bash explicitly in AllowTools must remain allowed: denied=%+v ro=%v", denied, expTC.EffectiveReadOnly)
	}
}

func TestSubagentBatchCancelImmediateResumeConcurrency(t *testing.T) {
	ctx := context.Background()
	var (
		modRef        atomic.Pointer[Module]
		fastFinishSID atomic.Value
		startGate     chan struct{}
		startEntered  chan struct{}
		gateMu        sync.Mutex
	)
	svc, _, rt, store, parentID := newTestCollabEnv(t, func(sid, _ string, _ bool) bool {
		if want, _ := fastFinishSID.Load().(string); want != "" && want == sid {
			// 模拟极快回合在 Start 返回前就触发 HandleTurnFinished。
			if m := modRef.Load(); m != nil {
				m.HandleTurnFinished(ctx, sid, "completed", "done", "")
			}
			return true
		}
		gateMu.Lock()
		entered, gate := startEntered, startGate
		gateMu.Unlock()
		if entered != nil && gate != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate
		}
		return true
	})
	mod := NewModule(svc, t.TempDir(), Options{LoadMessages: store.Messages})
	modRef.Store(mod)
	t.Cleanup(mod.Close)

	taskT := findTool(t, mod, subagent.ToolTask)
	out := taskT.Execute(ctx, &agent.ToolContext{SessionID: parentID, CallID: "c-batch-1"}, json.RawMessage(`{"agent":"explore","prompt":"scan"}`))
	if out.IsError {
		t.Fatalf("dispatch failed: %s", out.Content)
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	_ = json.Unmarshal(out.Details, &det)

	// 1. 批量暂停遇无活跃后台轮次 -> 账本立即落入 TaskStopped -> ReleaseCancelledRuns 立即清掉旧 Cancelling 运行态；
	//    随后立刻原地 ResumeTask + 快速在 Start 内完成，不得误读旧 Cancelling=true 而变成 TaskStopped，且不得残留僵尸 activeRun。
	plan := mod.BeginCancelAllForParent(parentID, delivery.TaskStopParentStopped)
	runningIDs := make([]string, 0, len(plan.RunningTasks))
	for _, item := range plan.RunningTasks {
		runningIDs = append(runningIDs, item.TaskID)
	}
	affected, terminalIDs := svc.CancelLocalSubagentsOnUI(parentID, delivery.TaskStopParentStopped, plan.QueuedTaskIDs, runningIDs)
	if affected != 1 || !slices.Contains(terminalIDs, det.ID) {
		t.Fatalf("expected immediate terminal cancel for %s: affected=%d terminalIDs=%v", det.ID, affected, terminalIDs)
	}
	mod.ReleaseCancelledRuns(parentID, terminalIDs)

	var staleRunPresent bool
	mod.withSched(func(st *schedState) {
		staleRunPresent = st.runsByTask[det.ID] != nil || st.runBySession[det.ChildSessionID] != nil
	})
	if staleRunPresent {
		t.Fatal("ReleaseCancelledRuns must clear stale activeRun immediately for terminal tasks")
	}

	fastFinishSID.Store(det.ChildSessionID)
	resumed, err := mod.ResumeTask(ctx, parentID, det.ID, "continue now")
	fastFinishSID.Store("")
	if err != nil {
		t.Fatalf("immediate ResumeTask after batch cancel failed: %v", err)
	}
	if resumed.State != delivery.TaskDone {
		t.Fatalf("fast-finishing resumed task must settle as TaskDone (not stale parent_stopped), got %+v", resumed)
	}
	var leakedAfterFastFinish bool
	mod.withSched(func(st *schedState) {
		leakedAfterFastFinish = st.runsByTask[det.ID] != nil || st.runBySession[det.ChildSessionID] != nil || slices.Contains(st.runningByPar[parentID], det.ID)
	})
	if leakedAfterFastFinish {
		t.Fatal("registerActiveRun must not resurrect zombie activeRun after fast HandleTurnFinished")
	}

	// 2. 并发竞态压测：在 Start 阻塞期间并发触发 BeginCancelAllForParent + ResumeTask 循环，-race 下零数据竞争、零僵尸运行态。
	gateMu.Lock()
	startEntered = make(chan struct{}, 1)
	startGate = make(chan struct{})
	gateMu.Unlock()

	var resumeErr atomic.Value
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := mod.ResumeTask(ctx, parentID, det.ID, "racing resume"); err != nil {
			resumeErr.Store(err)
		}
	}()
	<-startEntered
	_ = mod.BeginCancelAllForParent(parentID, delivery.TaskStopParentStopped)
	close(startGate)
	wg.Wait()

	if resumeErr.Load() == nil {
		t.Fatal("ResumeTask racing against BeginCancelAllForParent must abort with cancellation")
	}
	var leakedAfterCancelRace bool
	mod.withSched(func(st *schedState) {
		leakedAfterCancelRace = st.runsByTask[det.ID] != nil || st.runBySession[det.ChildSessionID] != nil || len(st.runningByPar[parentID]) != 0
	})
	if leakedAfterCancelRace {
		t.Fatal("cancelled in-flight resume must not leave zombie activeRun or running slot")
	}
	if rec, ok := rt.Collab.Tasks().Get(det.ID); !ok || rec.State != delivery.TaskStopped {
		t.Fatalf("cancelled in-flight resume task must settle stopped: ok=%v rec=%+v", ok, rec)
	}

	// 3. 旧取消 ResumeTask（preRun1）在 Start 阻塞期间，发生批量取消并立刻原地启动同 taskID 的新 ResumeTask（preRun2）；
	//    随后 preRun1 退场时绝不可误删 preRun2 的槽位与运行映射（runsByTask / runBySession / runningByPar）。
	gateMu.Lock()
	startEntered = make(chan struct{}, 1)
	startGate = make(chan struct{})
	gateMu.Unlock()

	var staleErr atomic.Value
	var staleWG sync.WaitGroup
	staleWG.Add(1)
	go func() {
		defer staleWG.Done()
		if _, err := mod.ResumeTask(ctx, parentID, det.ID, "stale resume 1"); err != nil {
			staleErr.Store(err)
		}
	}()
	<-startEntered

	// 清空门控以便新的 ResumeTask（preRun2）不受 preRun1 阻塞，先批量取消再立刻原地续跑同 taskID。
	gateMu.Lock()
	staleGate := startGate
	startEntered = nil
	startGate = nil
	gateMu.Unlock()

	plan2 := mod.BeginCancelAllForParent(parentID, delivery.TaskStopParentStopped)
	runIDs2 := make([]string, 0, len(plan2.RunningTasks))
	for _, item := range plan2.RunningTasks {
		runIDs2 = append(runIDs2, item.TaskID)
	}
	_, termIDs2 := svc.CancelLocalSubagentsOnUI(parentID, delivery.TaskStopParentStopped, plan2.QueuedTaskIDs, runIDs2)
	mod.ReleaseCancelledRuns(parentID, termIDs2)

	resumed2, err := mod.ResumeTask(ctx, parentID, det.ID, "fresh resume 2")
	if err != nil || resumed2.State != delivery.TaskRunning {
		t.Fatalf("fresh ResumeTask (preRun2) must succeed: err=%v rec=%+v", err, resumed2)
	}
	var preRun2Ptr *activeRun
	mod.withSched(func(st *schedState) {
		preRun2Ptr = st.runsByTask[det.ID]
	})
	if preRun2Ptr == nil {
		t.Fatal("preRun2 must be registered in runsByTask")
	}

	// 放行旧的 preRun1 退场：必须报错退出，且绝不误删 preRun2 的运行态、映射或并发槽。
	close(staleGate)
	staleWG.Wait()
	if staleErr.Load() == nil {
		t.Fatal("stale preRun1 exiting after epoch advance must return cancellation error")
	}
	var intact bool
	mod.withSched(func(st *schedState) {
		intact = st.runsByTask[det.ID] == preRun2Ptr &&
			st.runBySession[det.ChildSessionID] == preRun2Ptr &&
			slices.Contains(st.runningByPar[parentID], det.ID)
	})
	if !intact {
		t.Fatal("stale preRun1 exit must not clobber newer preRun2 activeRun or running slot")
	}

	// 确认 preRun2 随后正常收尾落为 TaskDone。
	mod.HandleTurnFinished(ctx, det.ChildSessionID, "completed", "done", "")
	if rec, ok := rt.Collab.Tasks().Get(det.ID); !ok || rec.State != delivery.TaskDone {
		t.Fatalf("preRun2 must finish as TaskDone after stale preRun1 exited: ok=%v rec=%+v", ok, rec)
	}
}
