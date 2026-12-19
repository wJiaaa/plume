// full_access_approval_test.go 验证 IsProtectedApprovalFor 与 approval.EvaluateBash 在各权限档下的语义一致性。
package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/workspace"
)

func TestIsProtectedApprovalForConsistentWithEvaluateBash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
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
		name          string
		perm          PermissionMode
		readOnly      bool
		req           ApprovalRequest
		wantEsc       bool
		wantDataWrite bool
	}{
		{
			name: "full_benign_bash_escalate_not_protected",
			perm: PermissionFull,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo ok", "escalate": true}),
			},
			wantEsc: false,
		},
		{
			name: "auto_benign_bash_escalate_protected",
			perm: PermissionAuto,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo ok", "escalate": true}),
			},
			wantEsc: true,
		},
		{
			name:     "full_readonly_plan_escalate_protected",
			perm:     PermissionFull,
			readOnly: true,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "ls", "escalate": true}),
			},
			wantEsc: true,
		},
		{
			// 完全访问不出审批卡：硬红线命令在矩阵里不再强制人审，这里也不算提权保护。
			name: "full_zshrc_write_no_card",
			perm: PermissionFull,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo evil >> " + filepath.Join(home, ".zshrc"), "escalate": true}),
			},
			wantEsc: false,
		},
		{
			name: "ask_zshrc_write_protected",
			perm: PermissionAsk,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo evil >> " + filepath.Join(home, ".zshrc")}),
			},
			wantEsc: true,
		},
		{
			name: "full_datadir_write_no_card",
			perm: PermissionFull,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json"), "escalate": true}),
			},
			wantEsc:       false,
			wantDataWrite: true,
		},
		{
			name: "ask_datadir_write_protected",
			perm: PermissionAsk,
			req: ApprovalRequest{
				ToolName:  "bash",
				ToolInput: mustRaw(map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json")}),
			},
			wantEsc:       true,
			wantDataWrite: true,
		},
		{
			name: "full_plugin_process_escalate_still_protected",
			perm: PermissionFull,
			req: ApprovalRequest{
				ToolName: "process.escalate",
				Detail:   "echo hi",
			},
			wantEsc: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotEsc, gotData := IsProtectedApprovalFor(scope, tc.perm, tc.readOnly, tc.req)
			if gotEsc != tc.wantEsc || gotData != tc.wantDataWrite {
				t.Fatalf("IsProtectedApprovalFor() = (esc=%v, data=%v), want (esc=%v, data=%v)", gotEsc, gotData, tc.wantEsc, tc.wantDataWrite)
			}
		})
	}
}
