// full_access_approval_test.go 验证 CheckProtectedToolInput 与 approval.EvaluateBash/workspace.CheckWrite 在三档权限下的语义一致性。
package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/workspace"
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
