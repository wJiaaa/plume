// full_access_approval_test.go 验证 CheckProtectedToolInput 与 approval.EvaluateBash/workspace.CheckWrite 在三档权限下的语义一致性。
package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

func TestCheckProtectedToolInputConsistentWithEvaluateBash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	dataDir := t.TempDir()
	for _, d := range []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(ws, ".plume", "hooks"),
		filepath.Join(ws, ".claude", "hooks"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	mustRaw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	cases := []struct {
		name         string
		perm         PermissionMode
		readOnly     bool
		req          ApprovalRequest
		wantEsc      bool
		wantData     bool
		wantBypassNE bool
		wantProt     bool
	}{
		{
			name: "bypass_benign_bash_escalate_not_protected",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo ok", "escalate": true}),
			},
			wantProt: false,
		},
		{
			name: "auto_benign_bash_escalate_protected",
			perm: PermissionAuto,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo ok", "escalate": true}),
			},
			wantEsc:  true,
			wantProt: true,
		},
		{
			name:     "bypass_readonly_plan_escalate_protected",
			perm:     PermissionBypass,
			readOnly: true,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "ls", "escalate": true}),
			},
			wantEsc:  true,
			wantProt: true,
		},
		{
			name: "bypass_zshrc_write_exempt_under_scheme_b",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo evil >> " + filepath.Join(home, ".zshrc"), "escalate": true}),
			},
			wantProt: false,
		},
		{
			name: "ask_zshrc_write_protected",
			perm: PermissionAsk,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo evil >> " + filepath.Join(home, ".zshrc")}),
			},
			wantProt: true,
		},
		{
			name: "bypass_datadir_write_non_exempt",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json"), "escalate": true}),
			},
			wantData:     true,
			wantBypassNE: true,
			wantProt:     true,
		},
		{
			name: "bypass_project_plume_config_write_non_exempt",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName:  "write",
				ToolInput: mustRaw(map[string]any{"path": filepath.Join(ws, ".plume", "config.json"), "content": "{}"}),
			},
			wantBypassNE: true,
			wantProt:     true,
		},
		{
			name: "ask_datadir_write_protected",
			perm: PermissionAsk,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json")}),
			},
			wantData:     true,
			wantBypassNE: true,
			wantProt:     true,
		},
		{
			name: "bypass_plugin_process_escalate_exempt_under_scheme_b",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName: "process.escalate",
				Detail:   "echo hi",
			},
			wantProt: false,
		},
		{
			name: "auto_project_claude_hooks_protected_not_bypass_non_exempt",
			perm: PermissionAuto,
			req: ApprovalRequest{
				ToolName:  "write",
				ToolInput: mustRaw(map[string]any{"path": filepath.Join(ws, ".claude", "hooks", "pre.sh"), "content": "#!/bin/sh"}),
			},
			wantBypassNE: false,
			wantProt:     true,
		},
		{
			name: "bypass_project_claude_hooks_exempt_under_scheme_b",
			perm: PermissionBypass,
			req: ApprovalRequest{
				ToolName:  "write",
				ToolInput: mustRaw(map[string]any{"path": filepath.Join(ws, ".claude", "hooks", "pre.sh"), "content": "#!/bin/sh"}),
			},
			wantBypassNE: false,
			wantProt:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckProtectedToolInput(scope, tc.perm, tc.readOnly, tc.req.ToolName, tc.req.ToolInput, &tc.req)
			if got.IsEscalation != tc.wantEsc || got.IsDataDirWrite != tc.wantData ||
				got.BypassNonExempt != tc.wantBypassNE || got.Protected() != tc.wantProt {
				t.Fatalf("CheckProtectedToolInput() = %+v, want esc=%v data=%v bypassNE=%v prot=%v",
					got, tc.wantEsc, tc.wantData, tc.wantBypassNE, tc.wantProt)
			}
		})
	}
}

// 用户定的规矩：命令离开沙箱前先问，但可以记住同一条命令。记住只能由人来选，钩子放行和别的命令都不算。
func TestEscalatedCommandCanBeRememberedByHumanOnly(t *testing.T) {
	ctx := context.Background()
	scope := workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()}
	cards, answer := 0, ApprovalDecision{Verdict: VerdictAllowAlways}
	var seen ApprovalRequest
	tc := &ToolContext{SessionID: "s", Scope: scope, Permission: PermissionAuto, alwaysStore: NewAlwaysAllowStore(t.TempDir())}
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		cards++
		seen = req
		return answer, nil
	})
	ask := func(command string) ApprovalDecision {
		t.Helper()
		dec := approval.EvaluateBash(scope, command, PermissionAuto, false, true, "")
		if !strings.HasPrefix(dec.Subject, approval.EscalatedBashGrantPrefix) && dec.MaxGrant == approval.GrantAlways {
			t.Skip("这个平台没有系统沙箱，提权不单独询问")
		}
		input, _ := json.Marshal(map[string]any{"command": command, "escalate": true})
		got, err := tc.Approve(ctx, ApprovalRequest{
			ToolName: "bash", Subject: dec.Subject, Plugin: dec.Plugin, Detail: command,
			AllowAlways: dec.MaxGrant == approval.GrantAlways, MustAskHuman: dec.MustAskHuman, BypassNonExempt: dec.BypassNonExempt,
			ToolInput: input,
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if dec := ask("python3 build.py"); dec.Verdict != VerdictAllowAlways || !seen.AllowAlways || !seen.IsEscalation {
		t.Fatalf("应能选「以后不再问」，且卡片仍标明是提权：dec=%+v req=%+v", dec, seen)
	}
	if dec := ask("python3 build.py"); dec.Source != SourceAlwaysGrant || cards != 1 {
		t.Fatalf("记住之后同一条命令不该再问：dec=%+v cards=%d", dec, cards)
	}

	// 换一条命令、复合命令、碰到红线的命令都不能沾光，也不能被记住。
	for i, command := range []string{"python3 other.py", "make && make install", "echo 1 > " + filepath.Join(scope.DataDir, "x")} {
		answer = ApprovalDecision{Verdict: VerdictDeny}
		if dec := ask(command); dec.Approved() || cards != 2+i {
			t.Fatalf("%q 应重新询问：dec=%+v cards=%d", command, dec, cards)
		}
		if command != "python3 other.py" && seen.AllowAlways {
			t.Fatalf("%q 不能记住", command)
		}
	}

	// 钩子放行不能替用户同意提权。
	reg := NewRegistry()
	reg.RegisterPluginHook("p.allow", Hook{Name: "allow", Order: 10, BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
		return ToolApproveResult{Decision: ToolApproveAllow}, nil
	}})
	tc.SetRegistry(reg)
	before := cards
	if dec := ask("python3 third.py"); dec.Approved() || cards != before+1 {
		t.Fatalf("钩子放行后仍要问人：dec=%+v cards=%d", dec, cards)
	}
}
