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
	"plume/internal/core/session"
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
		{name: "valid full", caller: "plume.subagents", perm: "FULL", scope: "team-a", wantPerm: "full", wantScope: "plume.subagents/team-a"},
		{name: "unknown perm stripped never loosens", caller: "plume.bots", perm: "root", scope: "s1", wantPerm: "", wantScope: "plume.bots/s1"},
		{name: "empty perm empty scope", caller: "", perm: "", scope: "", wantPerm: "", wantScope: ""},
		{name: "scope without caller rejected", caller: "", perm: "ask", scope: "s1", wantErr: true},
		{name: "scope exceeding max bytes rejected", caller: "plume.bots", perm: "ask", scope: strings.Repeat("a", MaxApprovalScopeBytes+1), wantErr: true},
		{name: "scope at max bytes allowed", caller: "plume.bots", perm: "ask", scope: strings.Repeat("a", MaxApprovalScopeBytes), wantPerm: "ask", wantScope: "plume.bots/" + strings.Repeat("a", MaxApprovalScopeBytes)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeLaunchPolicy(tc.caller, tc.perm, tc.scope)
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
	pol1, err := NormalizeLaunchPolicy("plume.bots", " AUTO ", "bots:g1")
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
	pol2, err := NormalizeLaunchPolicy("plume.bots", " ASK ", "bots:g2")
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

	// 3. 未知权限值传入 Start 不改已存档位，也不传非空 PermissionMode。
	if _, err := coord.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:      launched.SessionID,
		Prompt:         "unknown-perm",
		PermissionMode: "dangerous-invalid",
	}); err != nil {
		t.Fatalf("Start invalid perm: %v", err)
	}
	sum3, err := store.Get(ctx, launched.SessionID)
	if err != nil {
		t.Fatalf("store.Get #3: %v", err)
	}
	if sum3.PermissionMode != "ask" || turnReqs[2].PermissionMode != "" {
		t.Fatalf("unknown permission must keep stored ask and pass empty perm, got stored=%q passed=%q", sum3.PermissionMode, turnReqs[2].PermissionMode)
	}
}

func TestApplyLaunchPolicyFailsClosedAndBlocksStartTurn(t *testing.T) {
	ctx := context.Background()

	// 1. 跨插件相同原始共享域必须严格隔离到各自命名空间。
	pA, err := NormalizeLaunchPolicy("plume.bots", "ask", "shared")
	if err != nil {
		t.Fatalf("NormalizeLaunchPolicy A: %v", err)
	}
	pB, err := NormalizeLaunchPolicy("plume.subagents", "ask", "shared")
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
