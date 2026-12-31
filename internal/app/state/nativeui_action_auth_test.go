// nativeui_action_auth_test.go 验证受控原生动作点击瞬间的全链路二次鉴权、世代核验、审批不绕过、只读拦截与幂等防重入。
package state

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

func TestNativeActionClickAuthMatrixAndIdempotency(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	kernel := agent.NewKernel(nil, nil)
	rt := NewRuntime(RuntimeOptions{Store: store})
	rt.Agent = kernel
	defer rt.Close(time.Second, nil, nil)

	app := &App{
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sum.ID,
		Sessions:  []session.Summary{sum},
	}

	reg := app.NativeActionRegistry()
	if reg == nil {
		t.Fatal("NativeActionRegistry 不应为 nil")
	}
	reg.Register(workflow.NativeActionPolicy{
		Action:           "workspace.write_file",
		ReadOnly:         false,
		RequiresApproval: true,
		MinPermission:    "auto",
	})
	reg.Register(workflow.NativeActionPolicy{
		Action:           "workspace.inspect",
		ReadOnly:         true,
		RequiresApproval: false,
		MinPermission:    "ask",
	})

	runs := 0
	runOK := func() bool {
		runs++
		return true
	}

	// 1. 无真实用户手势绝不自动执行模型提案。
	res := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-nogesture", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "auto",
		UserGesture:      false,
	}, runOK)
	if res.Executed || res.Decision.Allowed || runs != 0 {
		t.Fatalf("无用户手势不得执行提案: res=%+v runs=%d", res, runs)
	}

	// 2. 不在白名单内的未知动作被拒绝。
	res = app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-unlisted", Action: "shell.exec_arbitrary", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "bypass",
		UserGesture:      true,
	}, runOK)
	if res.Executed || res.Decision.Allowed || runs != 0 {
		t.Fatalf("未入白名单动作必须拒绝: res=%+v runs=%d", res, runs)
	}

	// 3. 需审批动作绝不绕过审批自动执行（即使 bypass 权限下 RequiresApproval=true 也不可自动执行）。
	res = app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-approval", Action: "workspace.write_file", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "bypass",
		UserGesture:      true,
	}, runOK)
	if res.Executed || !res.Decision.Allowed || !res.Decision.NeedsApproval || runs != 0 {
		t.Fatalf("需审批动作必须拦截并保留 NeedsApproval=true，严禁自动执行: res=%+v runs=%d", res, runs)
	}

	// 4. 计划模式/只读清单下非只读动作被拒绝。
	app.AgentRuntime.Workflow.EnsureInit()
	app.AgentRuntime.Workflow.PlanModeBySess[sum.ID] = true
	res = app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-ro", Action: "workspace.write_file", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "bypass",
		UserGesture:      true,
	}, runOK)
	if res.Executed || res.Decision.Allowed || runs != 0 {
		t.Fatalf("计划模式只读约束下非只读动作必须被拒绝: res=%+v runs=%d", res, runs)
	}
	app.AgentRuntime.Workflow.PlanModeBySess[sum.ID] = false

	// 5. 合法只读手势执行成功，且重复点击同一 ProposalID 幂等拦截。
	res = app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-once", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "ask",
		UserGesture:      true,
	}, runOK)
	if !res.Executed || res.Duplicate || runs != 1 {
		t.Fatalf("首次合法只读动作应成功执行: res=%+v runs=%d", res, runs)
	}
	resDup := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-once", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "ask",
		UserGesture:      true,
	}, runOK)
	if resDup.Executed || !resDup.Duplicate || runs != 1 {
		t.Fatalf("重复点击同一 ProposalID 必须被幂等拦截: res=%+v runs=%d", resDup, runs)
	}

	// 6. 执行回调失败时释放幂等占坑，允许用户稍后重试。
	attempts := 0
	resFail := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-retry", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "ask",
		UserGesture:      true,
	}, func() bool {
		attempts++
		return false
	})
	if resFail.Executed || resFail.Duplicate || attempts != 1 {
		t.Fatalf("前置执行失败不应标记 Executed: res=%+v attempts=%d", resFail, attempts)
	}
	resRetry := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-retry", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "ask",
		UserGesture:      true,
	}, func() bool {
		attempts++
		return true
	})
	if !resRetry.Executed || attempts != 2 {
		t.Fatalf("释放占坑后重试同一提案应允许执行: res=%+v attempts=%d", resRetry, attempts)
	}

	// 7. 会话 ContextEpoch 递增后，旧世代提案必须立即失效。
	if _, err := store.BumpContextEpoch(ctx, sum.ID, false); err != nil {
		t.Fatalf("BumpContextEpoch: %v", err)
	}
	resStale := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-stale", Action: "workspace.inspect", SessionID: sum.ID, Epoch: 0},
		CurrentSessionID: sum.ID,
		PermissionMode:   "ask",
		UserGesture:      true,
	}, runOK)
	if resStale.Executed || resStale.Decision.Allowed || runs != 1 {
		t.Fatalf("旧世代提案必须因 Epoch 过期被拦截: res=%+v runs=%d", resStale, runs)
	}
}

func TestNativeActionRequiresTopLevelAndNonSteward(t *testing.T) {
	kernel := agent.NewKernel(nil, nil)
	rt := NewRuntime(RuntimeOptions{})
	rt.Agent = kernel
	defer rt.Close(time.Second, nil, nil)

	app := &App{
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: "sess-top",
		Sessions: []session.Summary{
			{ID: "sess-top"},
			{ID: "sess-child", ParentSessionID: "sess-top", Owner: "plume.subagents"},
		},
	}

	ran := 0
	// 子会话禁止触发原生动作。
	if ok := app.AuthorizeNativeUISend("sess-child", "seq:1:idx:0", "ok", "ok", "auto", 0, func() bool { ran++; return true }); ok || ran != 0 {
		t.Fatalf("子会话不得执行原生动作: ok=%v ran=%d", ok, ran)
	}

	// Steward 代管期间顶层会话仍遵循原生交互规则，可正常触发内建 nativeui.send。
	app.AgentRuntime.Steward = StewardBannerState{Active: true, PluginID: "plume.steward-demo"}
	if ok := app.AuthorizeNativeUISend("sess-top", "seq:1:idx:0", "ok", "ok", "auto", 0, func() bool { ran++; return true }); !ok || ran != 1 {
		t.Fatalf("代管期间顶层会话合法点击应正常执行: ok=%v ran=%d", ok, ran)
	}

	// 解除代管后顶层会话同样可正常执行内建 nativeui.send。
	app.AgentRuntime.Steward = StewardBannerState{}
	if ok := app.AuthorizeNativeUISend("sess-top", "seq:1:idx:1", "ok", "ok", "ask", 0, func() bool { ran++; return true }); !ok || ran != 2 {
		t.Fatalf("解除代管后顶层会话合法点击应成功执行: ok=%v ran=%d", ok, ran)
	}
}

func TestSessionEffectiveReadOnlyReadsAgentContextManifestDirectly(t *testing.T) {
	kernel := agent.NewKernel(nil, nil)
	rt := NewRuntime(RuntimeOptions{})
	rt.Agent = kernel
	defer rt.Close(time.Second, nil, nil)

	app := &App{
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: "sess-ro",
		Sessions:  []session.Summary{{ID: "sess-ro"}},
	}
	if app.SessionEffectiveReadOnly("sess-ro") {
		t.Fatal("未记录只读清单时 SessionEffectiveReadOnly 应为 false")
	}

	kernel.RecordContextManifest(agent.ContextManifestSnapshot{
		SessionID:         "sess-ro",
		EffectiveReadOnly: true,
	})
	if !app.SessionEffectiveReadOnly("sess-ro") {
		t.Fatal("Agent 上下文清单标为 EffectiveReadOnly 时 SessionEffectiveReadOnly 应为 true")
	}

	reg := app.NativeActionRegistry()
	reg.Register(workflow.NativeActionPolicy{
		Action:           "workspace.mutate",
		ReadOnly:         false,
		RequiresApproval: false,
		MinPermission:    "auto",
	})
	res := app.AuthorizeAndRunNativeAction(reg, NativeActionExecRequest{
		Proposal:         workflow.NativeActionProposal{ProposalID: "p-manifest-ro", Action: "workspace.mutate", SessionID: "sess-ro"},
		CurrentSessionID: "sess-ro",
		PermissionMode:   "bypass",
		UserGesture:      true,
	}, func() bool { return true })
	if res.Executed || res.Decision.Allowed {
		t.Fatalf("清单只读态下非只读原生动作必须被拦截: res=%+v", res)
	}

	kernel.RecordContextManifest(agent.ContextManifestSnapshot{
		SessionID:         "sess-ro",
		EffectiveReadOnly: false,
	})
	if app.SessionEffectiveReadOnly("sess-ro") {
		t.Fatal("Agent 清单切回非只读后 SessionEffectiveReadOnly 应回落 false")
	}
}
