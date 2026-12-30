// execution_state_test.go 验证五维 ExecutionState 四类只读解耦、辅助用途禁工具以及 RequestGate 并发撤销防漏发（-race）。
package agent

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

func TestExecutionScopeApprovePlanPreservesOtherReadOnlyFlags(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	// 1. 仅 PlanReadOnly=true 时批准计划解除只读。
	onlyPlan := ExecutionScope{PlanReadOnly: true}
	if !onlyPlan.EffectiveReadOnly() || onlyPlan.ApprovePlan().EffectiveReadOnly() {
		t.Fatalf("ApprovePlan must clear EffectiveReadOnly when only PlanReadOnly was set")
	}

	// 2. 与 PolicyReadOnly / IsolationReadOnly / InheritedReadOnly 叠加时，批准计划只清 PlanReadOnly，其余三类只读必须保留。
	for name, sc := range map[string]ExecutionScope{
		"policy":    {PlanReadOnly: true, PolicyReadOnly: true},
		"isolation": {PlanReadOnly: true, IsolationReadOnly: true},
		"inherited": {PlanReadOnly: true, InheritedReadOnly: true},
	} {
		after := sc.ApprovePlan()
		if after.PlanReadOnly || !after.EffectiveReadOnly() {
			t.Fatalf("%s: ApprovePlan must clear only PlanReadOnly while preserving EffectiveReadOnly=true, got=%+v", name, after)
		}
	}

	// 3. NewTurnToolContext.OnPlanApproved 在 PolicyReadOnly=true 时不得解除 EffectiveReadOnly 或提权至 PermissionAuto。
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k := NewKernel(store, NewRegistry())
	req := TurnRequest{
		SessionID:  sum.ID,
		Permission: PermissionAsk,
		Prompt:     PromptConfig{ReadOnly: true},
	}
	perm := PermissionAsk
	tc := k.NewTurnToolContext(ctx, &req, &perm, true, true)
	tc.ScopeState.PolicyReadOnly = true
	tc.OnPlanApproved(true)
	if !tc.EffectiveReadOnly || tc.ScopeState.PlanReadOnly || !tc.ScopeState.PolicyReadOnly {
		t.Fatalf("OnPlanApproved must keep EffectiveReadOnly=true when PolicyReadOnly is set, got=%+v", tc.ScopeState)
	}
	if perm != PermissionAsk || tc.Permission != PermissionAsk {
		t.Fatalf("OnPlanApproved must not escalate PermissionAsk when session remains read-only, got=%s/%s", perm, tc.Permission)
	}

	// 4. 辅助用途（Compaction / MemorySummary / Title）经 ContextResolver 解析后一律禁工具并强制只读。
	resolver := k.ContextResolver()
	for _, purpose := range []RequestPurpose{PurposeCompaction, PurposeMemorySummary, PurposeTitle} {
		if purpose.AllowsToolExecution() {
			t.Fatalf("purpose %s must forbid tool execution", purpose)
		}
		st, rErr := resolver.Resolve(ctx, ResolveInput{
			SessionID: sum.ID,
			Purpose:   purpose,
			Request:   TurnRequest{SessionID: sum.ID, Scope: workspace.Scope{CWD: t.TempDir()}},
		})
		if rErr != nil {
			t.Fatalf("Resolve(%s) failed: %v", purpose, rErr)
		}
		if !st.Scope.PolicyReadOnly || !st.Scope.EffectiveReadOnly() {
			t.Fatalf("auxiliary purpose %s must enforce PolicyReadOnly/EffectiveReadOnly, got=%+v", purpose, st.Scope)
		}
	}
}

func TestSerialRequestGateConcurrentRevocationAndPolicyTighteningRace(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k := NewKernel(store, NewRegistry())
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	gate := k.RequestGate()

	staleVer := ContextVersion{Epoch: 0, HistoryRevision: 0, PolicyRevision: 0, RevocationGen: 0}

	var (
		revokedDone        atomic.Bool
		postRevokeAdmitted atomic.Int64
		staleRejected      atomic.Int64
		wg                 sync.WaitGroup
	)
	const workers = 16
	const iters = 40

	startCh := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			for j := 0; j < iters; j++ {
				alreadyRevoked := revokedDone.Load()
				release, err := gate.Admit(ctx, sum.ID, staleVer)
				if err != nil {
					if !errors.Is(err, ErrStaleContextVersion) {
						t.Errorf("unexpected gate error: %v", err)
					}
					staleRejected.Add(1)
					continue
				}
				if alreadyRevoked {
					postRevokeAdmitted.Add(1)
				}
				release()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-startCh
		if err := k.RevokeSessionPrivacy(ctx, sum.ID, []string{"tu-secret-1"}, "[revoked]"); err != nil {
			t.Errorf("RevokeSessionPrivacy failed: %v", err)
		}
		revokedDone.Store(true)
		if err := k.TightenSessionPolicy(ctx, sum.ID); err != nil {
			t.Errorf("TightenSessionPolicy failed: %v", err)
		}
	}()

	close(startCh)
	wg.Wait()

	if postRevokeAdmitted.Load() != 0 {
		t.Fatalf("RequestGate leaked %d stale-epoch admissions after revocation completed", postRevokeAdmitted.Load())
	}
	if staleRejected.Load() == 0 {
		t.Fatalf("expected stale-epoch admissions to be rejected after concurrent revocation")
	}

	// 撤销与策略收紧后，旧世代 100% 被拒，重新解析的最新世代必须正常放行。
	if rel, err := gate.Admit(ctx, sum.ID, staleVer); !errors.Is(err, ErrStaleContextVersion) || rel != nil {
		if rel != nil {
			rel()
		}
		t.Fatalf("post-revocation stale Admit must return ErrStaleContextVersion, got err=%v", err)
	}
	freshState, err := k.ContextResolver().Resolve(ctx, ResolveInput{
		SessionID: sum.ID,
		Request:   TurnRequest{SessionID: sum.ID},
	})
	if err != nil {
		t.Fatalf("Resolve fresh state failed: %v", err)
	}
	if freshState.Version.Epoch < 2 || freshState.Version.RevocationGen < 1 || freshState.Version.PolicyRevision < 2 {
		t.Fatalf("unexpected fresh version after revocation+tightening: %+v", freshState.Version)
	}
	rel, err := gate.Admit(ctx, sum.ID, freshState.Version)
	if err != nil {
		t.Fatalf("fresh version must be admitted by RequestGate, got err=%v", err)
	}
	rel()
}

func TestResolveControlStateDoesNotMisclassifyReadOnlySubagentAsSidechat(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	parent, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	roSubagent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.sub-agents",
		Title:    "explore child",
	})
	if err != nil {
		t.Fatal(err)
	}
	isolatedChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID:        parent.ID,
		Owner:           "plume.sub-agents",
		IsolatedContext: true,
		Title:           "isolated child",
	})
	if err != nil {
		t.Fatal(err)
	}
	sideChat, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.side-chat",
		Title:    "side chat",
	})
	if err != nil {
		t.Fatal(err)
	}

	k := NewKernel(store, NewRegistry())
	if !k.IsSubagentSession(ctx, TurnRequest{SessionID: roSubagent.ID}) || k.IsSubagentSession(ctx, TurnRequest{SessionID: sideChat.ID}) {
		t.Fatal("持久化的子代理与侧聊会话应分别识别")
	}
	k.SetRoleResolver(func(sessionID string) *RoleBinding {
		if sessionID == roSubagent.ID {
			return &RoleBinding{ID: "explore", ReadOnly: true}
		}
		return nil
	})
	resolver := k.ContextResolver()

	// 1. 只读子智能体必须归类为 ControlChild，绝不可误判为 ControlSidechat。
	stRO, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: roSubagent.ID,
		Request:   TurnRequest{SessionID: roSubagent.ID},
	})
	if err != nil {
		t.Fatalf("Resolve(roSubagent) failed: %v", err)
	}
	if stRO.Control.Kind != ControlChild || stRO.Control.IsTopLevel || !stRO.Scope.PolicyReadOnly {
		t.Fatalf("read-only subagent must resolve as ControlChild (not ControlSidechat), got control=%+v scope=%+v", stRO.Control, stRO.Scope)
	}

	// 2. 隔离态子会话（非 plume.side-chat）必须归类为 ControlChild。
	stIso, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: isolatedChild.ID,
		Request:   TurnRequest{SessionID: isolatedChild.ID},
	})
	if err != nil {
		t.Fatalf("Resolve(isolatedChild) failed: %v", err)
	}
	if stIso.Control.Kind != ControlChild || stIso.Control.IsTopLevel || !stIso.Scope.IsolatedContext {
		t.Fatalf("isolated non-sidechat child must resolve as ControlChild, got control=%+v scope=%+v", stIso.Control, stIso.Scope)
	}

	// 3. 归属 plume.side-chat 的侧聊子会话必须归类为 ControlSidechat。
	stSide, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: sideChat.ID,
		Request:   TurnRequest{SessionID: sideChat.ID},
	})
	if err != nil {
		t.Fatalf("Resolve(sideChat) failed: %v", err)
	}
	if stSide.Control.Kind != ControlSidechat || stSide.Control.IsTopLevel {
		t.Fatalf("plume.side-chat child must resolve as ControlSidechat, got control=%+v", stSide.Control)
	}
}

func TestContextResolverUnattendedInteractionsAndPermissionCap(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	top, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spawnedInherit, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID:       top.ID,
		Owner:          "plume.sub-agents",
		PermissionMode: "inherit",
	})
	if err != nil {
		t.Fatal(err)
	}
	spawnedAsk, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID:       top.ID,
		Owner:          "plume.sub-agents",
		PermissionMode: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}

	k := NewKernel(store, NewRegistry())
	resolver := k.ContextResolver()

	// 1. AttendanceUnattended 与 PurposeBackgroundTask 单点关闭 AllowAskUser 等所有人类交互。
	for name, in := range map[string]ResolveInput{
		"unattended_attendance": {
			SessionID: top.ID,
			Purpose:   PurposeConversation,
			Request:   TurnRequest{SessionID: top.ID, Permission: PermissionBypass, Attendance: approval.AttendanceUnattended},
		},
		"background_purpose": {
			SessionID: top.ID,
			Purpose:   PurposeBackgroundTask,
			Request:   TurnRequest{SessionID: top.ID, Permission: PermissionBypass, Attendance: approval.AttendanceInteractive},
		},
	} {
		st, rErr := resolver.Resolve(ctx, in)
		if rErr != nil {
			t.Fatalf("%s: Resolve failed: %v", name, rErr)
		}
		if st.Control.Interactions.AllowAskUser || st.Control.AllowChoices || st.Control.AllowFollowup {
			t.Fatalf("%s must disable interactive tools/cards, got %+v", name, st.Control.Interactions)
		}
		if st.Scope.Permission != PermissionBypass {
			t.Fatalf("%s must preserve PermissionBypass, got %q", name, st.Scope.Permission)
		}
	}

	// 2. SpawnCap="inherit" 保留 bypass，SpawnCap="ask" 收紧为 ask，RoleCeiling="auto" 收紧为 auto。
	stInherit, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: spawnedInherit.ID,
		Request:   TurnRequest{SessionID: spawnedInherit.ID, Permission: PermissionBypass},
	})
	if err != nil || stInherit.Scope.Permission != PermissionBypass {
		t.Fatalf("inherit spawn cap must preserve bypass: err=%v perm=%q", err, stInherit.Scope.Permission)
	}
	stAsk, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: spawnedAsk.ID,
		Request:   TurnRequest{SessionID: spawnedAsk.ID, Permission: PermissionBypass},
	})
	if err != nil || stAsk.Scope.Permission != PermissionAsk {
		t.Fatalf("ask spawn cap must clamp bypass to ask: err=%v perm=%q", err, stAsk.Scope.Permission)
	}
	stRole, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: top.ID,
		Role:      &RoleBinding{ID: "review", PermissionCeiling: PermissionAuto},
		Request:   TurnRequest{SessionID: top.ID, Permission: PermissionBypass},
	})
	if err != nil || stRole.Scope.Permission != PermissionAuto {
		t.Fatalf("role ceiling auto must clamp bypass to auto: err=%v perm=%q", err, stRole.Scope.Permission)
	}
}

func TestContextResolverAndSessionGuardsFailClosedOnStoreErrors(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = store.Close()
		}
	}()

	top, err := store.CreateWithOptions(ctx, session.CreateOptions{
		IsolatedContext: true,
		Restricted:      true,
		PermissionMode:  "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	plainTop, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	k := NewKernel(store, NewRegistry())
	k.SetScratchManager(scratch.NewManager(t.TempDir()))
	resolver := k.ContextResolver()

	// 1. 合法的缺失会话 ID（如草稿或纯单测 ID）在健康存储上应正常按默认语义放行，不误报数据库故障。
	missingReq := TurnRequest{SessionID: "missing-session-id", Permission: PermissionAuto}
	missingState, err := resolver.Resolve(ctx, ResolveInput{SessionID: missingReq.SessionID, Request: missingReq})
	if err != nil {
		t.Fatalf("missing session on healthy store must not error: %v", err)
	}
	if !missingState.Control.IsTopLevel || missingState.Scope.IsolatedContext {
		t.Fatalf("missing session should keep normal top-level state, got control=%+v scope=%+v", missingState.Control, missingState.Scope)
	}
	if !k.IsTopLevelSession(ctx, missingReq) {
		t.Fatal("missing session on healthy store must remain top-level")
	}
	if IsSubagentTurn(ctx, store, missingReq) {
		t.Fatal("missing session without ParentID on healthy store must not be treated as subagent")
	}

	// 2. 已取消的 context 属于真实读取错误，所有状态与守卫必须 fail-closed。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := resolver.Resolve(canceledCtx, ResolveInput{SessionID: plainTop.ID, Request: TurnRequest{SessionID: plainTop.ID}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Resolve with canceled ctx want context.Canceled, got %v", err)
	}
	if k.IsTopLevelSession(canceledCtx, TurnRequest{SessionID: plainTop.ID}) {
		t.Fatal("IsTopLevelSession must fail closed (false) on canceled ctx")
	}
	if !IsSubagentTurn(canceledCtx, store, TurnRequest{SessionID: plainTop.ID}) {
		t.Fatal("IsSubagentTurn must fail closed (true) on canceled ctx")
	}

	// 3. 关闭会话库触发真实存储读取错误后，解析器、顶层/子代理守卫、RequestGate 与资源鉴权全部 fail-closed。
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true

	stClosed, err := resolver.Resolve(ctx, ResolveInput{
		SessionID: top.ID,
		Request:   TurnRequest{SessionID: top.ID, Permission: PermissionBypass},
	})
	if err == nil {
		t.Fatal("Resolve on closed store must return non-nil error")
	}
	if stClosed.Control.IsTopLevel || !stClosed.Scope.IsolatedContext || !stClosed.Scope.EffectiveReadOnly() || stClosed.Scope.Permission != PermissionAsk {
		t.Fatalf("Resolve on closed store must also return fail-closed ExecutionState, got control=%+v scope=%+v", stClosed.Control, stClosed.Scope)
	}
	if k.IsTopLevelSession(ctx, TurnRequest{SessionID: plainTop.ID}) {
		t.Fatal("IsTopLevelSession on closed store must fail closed (false)")
	}
	if !k.IsSubagentSession(ctx, TurnRequest{SessionID: plainTop.ID}) {
		t.Fatal("IsSubagentSession on closed store must fail closed (true)")
	}
	if rel, gErr := k.RequestGate().Admit(ctx, top.ID, ContextVersion{}); gErr == nil {
		if rel != nil {
			rel()
		}
		t.Fatal("RequestGate.Admit on closed store must fail closed")
	}
	if _, rErr := k.ResourceRouter().Resolve(ctx, "scratch://", resources.Scope{SessionID: top.ID}); !errors.Is(rErr, resources.ErrUnauthorized) {
		t.Fatalf("ResourceRouter on closed store want ErrUnauthorized, got %v", rErr)
	}
}
