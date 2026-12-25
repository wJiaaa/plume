// policy_parity_test.go 验证 LaunchPolicy 统一策略源以及 Launch/Start 两条路径对 PermissionMode 和 ApprovalScope 的完全对等性。
package subsessions

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

func openParityStore(t *testing.T) *session.Store {
	t.Helper()
	st, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestNormalizeLaunchPolicyMatrix(t *testing.T) {
	cases := []struct {
		name      string
		caller    string
		perm      string
		scope     string
		wantPerm  string
		wantScope string
		wantErr   bool
	}{
		{name: "valid ask and scoped", caller: "plume.bots", perm: " ASK ", scope: " group:1 ", wantPerm: "ask", wantScope: "plume.bots/group:1"},
		{name: "valid auto no scope", caller: "plume.bots", perm: "auto", scope: "", wantPerm: "auto", wantScope: ""},
		{name: "valid inherit clears cap", caller: "plume.bots", perm: " INHERIT ", scope: "team-a", wantPerm: PermissionInherit, wantScope: "plume.bots/team-a"},
		{name: "legacy full stripped never loosens", caller: "plume.subagents", perm: "FULL", scope: "team-a", wantPerm: "", wantScope: "plume.subagents/team-a"},
		{name: "bypass stripped never loosens", caller: "plume.subagents", perm: "bypass", scope: "team-a", wantPerm: "", wantScope: "plume.subagents/team-a"},
		{name: "unknown perm stripped never loosens", caller: "plume.bots", perm: "root", scope: "s1", wantPerm: "", wantScope: "plume.bots/s1"},
		{name: "empty perm empty scope", caller: "", perm: "", scope: "", wantPerm: "", wantScope: ""},
		{name: "scope without caller rejected", caller: "", perm: "ask", scope: "s1", wantErr: true},
		{name: "scope exceeding max bytes rejected", caller: "plume.bots", perm: "ask", scope: strings.Repeat("a", MaxApprovalScopeBytes+1), wantErr: true},
		{name: "scope at max bytes allowed", caller: "plume.bots", perm: "ask", scope: strings.Repeat("a", MaxApprovalScopeBytes), wantPerm: "ask", wantScope: "plume.bots/" + strings.Repeat("a", MaxApprovalScopeBytes)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeLaunchPolicy(tc.caller, tc.perm, tc.scope, "")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got policy %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.PermissionMode != tc.wantPerm || got.ApprovalScope != tc.wantScope {
				t.Fatalf("got=%+v want={PermissionMode:%q ApprovalScope:%q}", got, tc.wantPerm, tc.wantScope)
			}
		})
	}
}

func TestLaunchAndStartPolicyParity(t *testing.T) {
	ctx := context.Background()
	store := openParityStore(t)
	var turnReqs []SubsessionTurnRequest
	coord := NewDefaultCollabSubsessionCoordinator(CollabSubsessionConfig{
		Store: store,
		StartTurn: func(_ context.Context, req SubsessionTurnRequest) (string, error) {
			turnReqs = append(turnReqs, req)
			return "turn-1", nil
		},
	})

	// 1. Launch + StartTurn 应与 Start 一样持久化规整后的 PermissionMode 与 ApprovalScope，并把 PermissionMode 透传给 StartTurn。
	pol1, err := NormalizeLaunchPolicy("plume.bots", " AUTO ", "bots:g1", "")
	if err != nil {
		t.Fatalf("NormalizeLaunchPolicy: %v", err)
	}
	launched, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		CWD:            "/repo/app",
		Owner:          "plume.bots",
		Title:          "Worker",
		PermissionMode: pol1.PermissionMode,
		ApprovalScope:  pol1.ApprovalScope,
		StartTurn:      true,
		Prompt:         "hello",
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	sum, err := store.Get(ctx, launched.SessionID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if sum.PermissionMode != "auto" || sum.ApprovalScope != "plume.bots/bots:g1" {
		t.Fatalf("Launch stored policy mismatch: perm=%q scope=%q", sum.PermissionMode, sum.ApprovalScope)
	}
	if len(turnReqs) != 1 || turnReqs[0].PermissionMode != "auto" {
		t.Fatalf("Launch StartTurn must receive normalized PermissionMode, got %+v", turnReqs)
	}

	// 2. Start 收紧档位并更新作用域时，遵循同一规整语义并先落库再开轮。
	pol2, err := NormalizeLaunchPolicy("plume.bots", " ASK ", "bots:g2", "")
	if err != nil {
		t.Fatalf("NormalizeLaunchPolicy #2: %v", err)
	}
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:      launched.SessionID,
		Prompt:         "tighten",
		PermissionMode: pol2.PermissionMode,
		ApprovalScope:  pol2.ApprovalScope,
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sum2, err := store.Get(ctx, launched.SessionID)
	if err != nil {
		t.Fatalf("store.Get #2: %v", err)
	}
	if sum2.PermissionMode != "ask" || sum2.ApprovalScope != "plume.bots/bots:g2" {
		t.Fatalf("Start stored policy mismatch: perm=%q scope=%q", sum2.PermissionMode, sum2.ApprovalScope)
	}
	if len(turnReqs) != 2 || turnReqs[1].PermissionMode != "ask" {
		t.Fatalf("Start StartTurn must receive tightened PermissionMode, got %+v", turnReqs)
	}

	// 3. 未知或禁止的宽松权限值（含 full / bypass）传入 Start 不改已存档位，也不传非空 PermissionMode。
	for _, rejected := range []string{"dangerous-invalid", "full", "bypass"} {
		if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
			SessionID:      launched.SessionID,
			Prompt:         "rejected-" + rejected,
			PermissionMode: rejected,
		}); err != nil {
			t.Fatalf("Start rejected perm %q: %v", rejected, err)
		}
		sumRej, err := store.Get(ctx, launched.SessionID)
		if err != nil {
			t.Fatalf("store.Get after %q: %v", rejected, err)
		}
		if sumRej.PermissionMode != "ask" || turnReqs[len(turnReqs)-1].PermissionMode != "" {
			t.Fatalf("perm %q must keep stored ask and pass empty perm, got stored=%q passed=%q", rejected, sumRej.PermissionMode, turnReqs[len(turnReqs)-1].PermissionMode)
		}
	}

	// 4. 传入显式清除哨兵 inherit 时解除已存的 ask 上限并透传给 StartTurn；新建会话传 inherit 时落库为空串。
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:      launched.SessionID,
		Prompt:         "restore-follow",
		PermissionMode: PermissionInherit,
	}); err != nil {
		t.Fatalf("Start inherit: %v", err)
	}
	sumInherit, err := store.Get(ctx, launched.SessionID)
	if err != nil {
		t.Fatalf("store.Get inherit: %v", err)
	}
	if sumInherit.PermissionMode == "ask" || approval.NormalizeCapMode(approval.PermissionMode(sumInherit.PermissionMode)) != "" {
		t.Fatalf("Start(inherit) must clear stored ask cap, got stored=%q", sumInherit.PermissionMode)
	}
	if got := turnReqs[len(turnReqs)-1].PermissionMode; got != PermissionInherit {
		t.Fatalf("Start(inherit) must forward inherit to StartTurn, got %q", got)
	}

	launchedInherit, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		CWD:            "/repo/app",
		Owner:          "plume.bots",
		Title:          "FollowBot",
		PermissionMode: PermissionInherit,
	})
	if err != nil {
		t.Fatalf("Launch inherit: %v", err)
	}
	sumNewInherit, err := store.Get(ctx, launchedInherit.SessionID)
	if err != nil {
		t.Fatalf("store.Get new inherit: %v", err)
	}
	if sumNewInherit.PermissionMode != "" {
		t.Fatalf("Launch(inherit) must persist empty Summary.PermissionMode, got %q", sumNewInherit.PermissionMode)
	}
}

func TestApplyLaunchPolicyFailsClosedAndBlocksStartTurn(t *testing.T) {
	ctx := context.Background()

	// 1. 跨插件相同原始共享域必须严格隔离到各自命名空间。
	pA, err := NormalizeLaunchPolicy("plume.bots", "ask", "shared", "")
	if err != nil {
		t.Fatalf("NormalizeLaunchPolicy A: %v", err)
	}
	pB, err := NormalizeLaunchPolicy("plume.subagents", "ask", "shared", "")
	if err != nil {
		t.Fatalf("NormalizeLaunchPolicy B: %v", err)
	}
	if pA.ApprovalScope == pB.ApprovalScope || pA.ApprovalScope != "plume.bots/shared" || pB.ApprovalScope != "plume.subagents/shared" {
		t.Fatalf("cross-plugin approval scopes must stay disjoint: A=%q B=%q", pA.ApprovalScope, pB.ApprovalScope)
	}

	// 2. 空策略允许 nil store，非空策略缺少 store 必须返回 CodeUnsupported 失败阻断。
	if err := ApplyLaunchPolicy(ctx, nil, "sess-1", LaunchPolicy{}); err != nil {
		t.Fatalf("empty policy with nil store should succeed, got %v", err)
	}
	err = ApplyLaunchPolicy(ctx, nil, "sess-1", pA)
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeUnsupported {
		t.Fatalf("non-empty policy with nil store must return CodeUnsupported, got %v", err)
	}

	// 3. 写库失败时 Start 必须立即返回错误并阻断 StartTurn 执行。
	store := openParityStore(t)
	sess, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: "/repo/app", Owner: "plume.bots", Title: "fail-closed"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	startTurnCalls := 0
	coord := NewDefaultCollabSubsessionCoordinator(CollabSubsessionConfig{
		Store: store,
		StartTurn: func(_ context.Context, _ SubsessionTurnRequest) (string, error) {
			startTurnCalls++
			return "should-not-run", nil
		},
	})
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:      sess.ID,
		Prompt:         "must block",
		PermissionMode: "ask",
		ApprovalScope:  "plume.bots/shared",
	}); err == nil {
		t.Fatal("Start must fail when persisting launch policy fails")
	}
	if startTurnCalls != 0 {
		t.Fatalf("StartTurn must be blocked when SetLaunchSettings fails, got %d calls", startTurnCalls)
	}
}

func TestReadOnlyRolePolicyStripsQualifiedLSPRename(t *testing.T) {
	if !IsWriteOrExecToolName("com.plumeai.code-index/lsp_rename", "") {
		t.Fatal("com.plumeai.code-index/lsp_rename must be classified as write/exec tool")
	}
	if !IsWriteOrExecToolName("lsp_rename", "") {
		t.Fatal("lsp_rename must be classified as write/exec tool")
	}
	if !IsKnownReadOnlyToolName("com.plumeai.code-index/lsp") || !IsKnownReadOnlyToolName("com.plumeai.code-index/symbol") {
		t.Fatal("qualified lsp and symbol must be classified as known read-only tools")
	}

	rawAllow := []string{
		"read",
		"com.plumeai.code-index/lsp",
		"com.plumeai.code-index/symbol",
		"lsp_rename",
		"com.plumeai.code-index/lsp_rename",
	}
	policy := buildRoleToolPolicy(context.Background(), "sess-ro-1", pluginapi.SubsessionLaunchRequest{
		Role:          "explore",
		ReadOnly:      true,
		ToolAllowlist: &rawAllow,
	})
	want := []string{
		"read",
		"com.plumeai.code-index/lsp",
		"com.plumeai.code-index/symbol",
	}
	if !slices.Equal(policy.ToolAllowlist, want) {
		t.Fatalf("read-only buildRoleToolPolicy allowlist = %v, want %v", policy.ToolAllowlist, want)
	}

	emptyAllow := []string{}
	emptyPolicy := buildRoleToolPolicy(context.Background(), "sess-deny-all", pluginapi.SubsessionLaunchRequest{
		Role:          "locked",
		ToolAllowlist: &emptyAllow,
	})
	if !emptyPolicy.StrictAllowlist || emptyPolicy.ToolAllowlist == nil || len(emptyPolicy.ToolAllowlist) != 0 {
		t.Fatalf("explicit empty ToolAllowlist must produce StrictAllowlist=true and non-nil empty slice, got %+v", emptyPolicy)
	}
	unrestricted := buildRoleToolPolicy(context.Background(), "sess-open", pluginapi.SubsessionLaunchRequest{
		Role:          "open",
		ToolAllowlist: nil,
	})
	if unrestricted.StrictAllowlist || unrestricted.ToolAllowlist != nil {
		t.Fatalf("nil ToolAllowlist must remain non-strict, got %+v", unrestricted)
	}
}

func TestPluginLaunchRejectsAcceptPolicy(t *testing.T) {
	ctx := context.Background()
	store := openParityStore(t)

	// 1. 插件声明 accept 一律以 CodePermissionDenied 硬拒，未知值返回 CodeInvalidArgument。
	if _, err := NormalizeLaunchPolicy("plume.bots", "auto", "g1", "accept"); err == nil {
		t.Fatal("NormalizeLaunchPolicy must reject accept")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied for accept, got %v", err)
		}
	}
	if _, err := NormalizePluginPeerInbound("ACCEPT"); err == nil {
		t.Fatal("NormalizePluginPeerInbound must reject ACCEPT")
	}
	if _, err := NormalizePluginPeerInbound("wildcard"); err == nil {
		t.Fatal("NormalizePluginPeerInbound must reject unknown policy")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("expected CodeInvalidArgument for unknown policy, got %v", err)
		}
	}

	startCalls := 0
	coord := NewDefaultCollabSubsessionCoordinator(CollabSubsessionConfig{
		Store: store,
		StartTurn: func(_ context.Context, _ SubsessionTurnRequest) (string, error) {
			startCalls++
			return "turn-ok", nil
		},
	})

	// 2. Launch 携带 PeerInbound="accept" 必须拒绝且零孤儿会话。
	if _, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		CWD:         "/repo/app",
		Owner:       "plume.bots",
		Title:       "Bad Bot",
		PeerInbound: "accept",
	}); err == nil {
		t.Fatal("Coordinator.Launch must reject PeerInbound=accept")
	}
	if all, _ := store.List(ctx); len(all) != 0 {
		t.Fatalf("rejected Launch must leave 0 sessions, got %d", len(all))
	}

	// 3. Launch 携带合法 mode_parity 落库成功；Start 尝试提宽为 accept 被拒且不触发开轮，收紧为 refuse 成功落库。
	launched, err := coord.Launch(ctx, pluginapi.SubsessionLaunchRequest{
		CWD:         "/repo/app",
		Owner:       "plume.bots",
		Title:       "OptIn Bot",
		PeerInbound: "mode_parity",
	})
	if err != nil {
		t.Fatalf("Launch mode_parity failed: %v", err)
	}
	sum, err := store.Get(ctx, launched.SessionID)
	if err != nil || sum.PeerInbound != "mode_parity" {
		t.Fatalf("expected persisted PeerInbound=mode_parity, got sum=%+v err=%v", sum, err)
	}
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:   launched.SessionID,
		Prompt:      "try loosen",
		PeerInbound: "accept",
	}); err == nil {
		t.Fatal("Coordinator.Start must reject PeerInbound=accept")
	}
	if startCalls != 0 {
		t.Fatalf("StartTurn must not execute when PeerInbound=accept is rejected, got %d", startCalls)
	}
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:   launched.SessionID,
		Prompt:      "tighten to refuse",
		PeerInbound: "refuse",
	}); err != nil {
		t.Fatalf("Start refuse failed: %v", err)
	}
	sum2, err := store.Get(ctx, launched.SessionID)
	if err != nil || sum2.PeerInbound != "refuse" {
		t.Fatalf("expected persisted PeerInbound=refuse, got sum=%+v err=%v", sum2, err)
	}
}

func TestSubagentAISteerNeverPromotesCauseHuman(t *testing.T) {
	ctx := context.Background()
	store := openParityStore(t)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Parent"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.subagents", Title: "Child"})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	ledger := delivery.NewTaskLedger()
	if err := ledger.Upsert(delivery.TaskRecord{
		ID:              "sa-steer-1",
		ParentSessionID: parent.ID,
		ChildSessionID:  child.ID,
		Owner:           "plume.subagents",
		State:           delivery.TaskRunning,
		ResultText:      "stale-result-from-prev-turn",
	}); err != nil {
		t.Fatalf("upsert task: %v", err)
	}
	causes := delivery.NewCauseTracker()
	causes.Begin(child.ID, "turn-child-1", delivery.TurnCause{By: delivery.CauseLaunch, SourceID: parent.ID, PluginID: "plume.subagents"})

	waitingApproval := false
	steerIdleFallback := false
	var (
		gotSteerReqs []SubsessionSteerRequest
		startTurns   []SubsessionTurnRequest
		sawCleanTask bool
	)
	coord := NewDefaultCollabSubsessionCoordinator(CollabSubsessionConfig{
		Store:        store,
		TaskLedger:   ledger,
		CauseTracker: causes,
		IsWaitingApproval: func(_ context.Context, sid string) bool {
			return sid == child.ID && waitingApproval
		},
		SteerTurn: func(_ context.Context, req SubsessionSteerRequest) (bool, string, error) {
			gotSteerReqs = append(gotSteerReqs, req)
			if steerIdleFallback {
				return false, "", nil
			}
			return true, "turn-child-1", nil
		},
		StartTurn: func(_ context.Context, req SubsessionTurnRequest) (string, error) {
			startTurns = append(startTurns, req)
			if rec, ok := ledger.Get(req.TaskID); ok {
				sawCleanTask = rec.State == delivery.TaskRunning && rec.ResultText == "" && rec.Error == ""
			}
			return "turn-child-2", nil
		},
	})

	// 1. 正常运行中插话：走 SteerTurn、返回 Steered=true、绝不升格 CauseHuman 且不重开新轮。
	steerCtx := WithCollabCallerPlugin(ctx, "plume.subagents")
	res, err := coord.Start(steerCtx, pluginapi.SubsessionStartRequest{
		SessionID: child.ID,
		TaskID:    "sa-steer-1",
		Prompt:    "focus on auth handler",
		Steer:     true,
	})
	if err != nil || !res.Steered || res.TurnID != "turn-child-1" {
		t.Fatalf("expected steered=true on running child, got res=%+v err=%v", res, err)
	}
	if len(gotSteerReqs) != 1 || gotSteerReqs[0].ParentSessionID != parent.ID || len(startTurns) != 0 {
		t.Fatalf("unexpected steer/start calls: steer=%+v start=%+v", gotSteerReqs, startTurns)
	}
	if c, ok := causes.Current(child.ID); !ok || c.By != delivery.CauseLaunch || causes.CanAutoSpawn(child.ID) {
		t.Fatalf("AI steer must preserve CauseLaunch and never promote to CauseHuman, got cause=%+v canAutoSpawn=%v", c, causes.CanAutoSpawn(child.ID))
	}

	// 2. 卡人工审批态同时阻断 Start(Steer:true) 与父 AI stop_subagent CancelTask。
	waitingApproval = true
	if _, err := coord.Start(steerCtx, pluginapi.SubsessionStartRequest{
		SessionID: child.ID,
		TaskID:    "sa-steer-1",
		Prompt:    "blocked while waiting approval",
		Steer:     true,
	}); err == nil {
		t.Fatal("Start(Steer:true) must fail when child is waiting for human approval")
	}
	if _, err := coord.CancelTask(steerCtx, pluginapi.SubsessionCancelTaskRequest{
		TaskID:          "sa-steer-1",
		ParentSessionID: parent.ID,
		ChildSessionID:  child.ID,
		Reason:          "stopped_by_parent",
		StopSession:     true,
	}); err == nil {
		t.Fatal("CancelTask(stopped_by_parent) must fail when child is waiting for human approval")
	}
	if rec, ok := ledger.Get("sa-steer-1"); !ok || rec.State != delivery.TaskRunning {
		t.Fatalf("rejected stop must leave task running, got ok=%v rec=%+v", ok, rec)
	}

	// 3. 送达瞬间子会话已落回空闲且任务已终态：无缝退化为普通 resume，且在 StartTurn 前已由 BeginResume 清空旧 ResultText。
	waitingApproval = false
	steerIdleFallback = true
	if rec, ok := ledger.Get("sa-steer-1"); ok {
		rec.State = delivery.TaskDone
		rec.ResultText = "stale-prev-answer"
		_ = ledger.Upsert(rec)
	}
	resFallback, err := coord.Start(steerCtx, pluginapi.SubsessionStartRequest{
		SessionID: child.ID,
		TaskID:    "sa-steer-1",
		Prompt:    "follow-up after finish race",
		Steer:     true,
	})
	if err != nil || resFallback.Steered || resFallback.TurnID != "turn-child-2" || !sawCleanTask {
		t.Fatalf("expected seamless idle fallback with BeginResume clearing stale result, res=%+v sawClean=%v err=%v", resFallback, sawCleanTask, err)
	}
}
