// policy_parity_test.go 验证子会话能力网关边界的权限/共享域/入站策略归一化、受限作用域强校验以及委托 L1 rolepolicy 的工具读写分类。
package subsessions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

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

func TestNormalizePluginPeerInboundStrictPolicy(t *testing.T) {
	for _, allowed := range []string{"", "mode_parity", "HOLD", "refuse"} {
		got, err := NormalizePluginPeerInbound(allowed)
		if err != nil || got != strings.ToLower(strings.TrimSpace(allowed)) {
			t.Fatalf("expected %q allowed, got=%q err=%v", allowed, got, err)
		}
	}
	if _, err := NormalizeLaunchPolicy("plume.bots", "auto", "g1", "accept"); err == nil {
		t.Fatal("NormalizeLaunchPolicy must reject accept")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied for accept, got %v", err)
		}
	}
	if _, err := NormalizePluginPeerInbound("wildcard"); err == nil {
		t.Fatal("NormalizePluginPeerInbound must reject unknown policy")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("expected CodeInvalidArgument for unknown policy, got %v", err)
		}
	}
}

func TestPrepareScopedLaunchAndContextHelpers(t *testing.T) {
	base := context.Background()
	withCaller := WithCollabCallerPlugin(base, " com.example.bot ")
	if got := CollabCallerPluginFromContext(withCaller); got != "com.example.bot" {
		t.Fatalf("CollabCallerPluginFromContext = %q, want com.example.bot", got)
	}

	roCaller := capgate.CallerIdentity{
		PluginID:     "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession, Scope: "owned-readonly"}},
	}
	for _, bad := range []pluginapi.SubsessionLaunchRequest{
		{Owner: "plume.subagents"},
		{ParentSessionID: "parent-1"},
		{ForkFromSessionID: "fork-1"},
		{Steward: "dev.example.bots"},
		{UseWorktree: true},
		{RunWorktreeInit: true},
	} {
		if _, _, err := PrepareScopedLaunch(base, roCaller, bad); err == nil {
			t.Fatalf("expected owned-readonly launch %+v rejected", bad)
		}
	}
	roCtx, roReq, err := PrepareScopedLaunch(base, roCaller, pluginapi.SubsessionLaunchRequest{Title: "bot"})
	if err != nil {
		t.Fatalf("valid owned-readonly launch failed: %v", err)
	}
	flags := ScopeFlagsFromContext(roCtx)
	if roReq.Owner != "dev.example.bots" || !roReq.ReadOnly || !flags.Restricted || !flags.ReadOnly || !flags.IsolatedContext {
		t.Fatalf("unexpected owned-readonly launch result: req=%+v flags=%+v", roReq, flags)
	}

	wtCaller := capgate.CallerIdentity{
		PluginID:     "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession, Scope: "owned-worktree"}},
	}
	if _, _, err := PrepareScopedLaunch(base, wtCaller, pluginapi.SubsessionLaunchRequest{ReadOnly: false, UseWorktree: false}); err == nil {
		t.Fatal("owned-worktree writable launch without useWorktree must fail")
	}
	if _, _, err := PrepareScopedLaunch(base, wtCaller, pluginapi.SubsessionLaunchRequest{UseWorktree: true, RunWorktreeInit: true}); err == nil {
		t.Fatal("owned-worktree launch with runWorktreeInit must fail")
	}
	wtCtx, _, err := PrepareScopedLaunch(base, wtCaller, pluginapi.SubsessionLaunchRequest{UseWorktree: true})
	if err != nil || !ScopeFlagsFromContext(wtCtx).RequireWorktree {
		t.Fatalf("expected RequireWorktree flag set, err=%v flags=%+v", err, ScopeFlagsFromContext(wtCtx))
	}

	unscopedExternal := capgate.CallerIdentity{
		PluginID:     "com.example.full",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}},
	}
	if _, _, err := PrepareScopedLaunch(base, unscopedExternal, pluginapi.SubsessionLaunchRequest{Owner: "plume.other"}); err == nil {
		t.Fatal("external plugin must not forge foreign owner")
	}
	plumeNamed := capgate.CallerIdentity{
		PluginID:     "plume.legacy-demo",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}},
	}
	if _, _, err := PrepareScopedLaunch(base, plumeNamed, pluginapi.SubsessionLaunchRequest{Owner: "com.example.other"}); err == nil {
		t.Fatal("plume.* plugin caller must not forge foreign owner either")
	}
	unscopedCtx, _, err := PrepareScopedLaunch(base, unscopedExternal, pluginapi.SubsessionLaunchRequest{Owner: "com.example.full"})
	if err != nil || ScopeFlagsFromContext(unscopedCtx).Restricted {
		t.Fatalf("unscoped external plugin must not be force-restricted, err=%v flags=%+v", err, ScopeFlagsFromContext(unscopedCtx))
	}
}
