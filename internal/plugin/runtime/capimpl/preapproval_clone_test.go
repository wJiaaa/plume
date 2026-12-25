// preapproval_clone_test.go 验证 capimpl 克隆子能力 ToolContext 时立即清零外层一次性预批准，防止跨子能力复用。
package capimpl

import (
	"context"
	"encoding/json"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

func TestCloneToolContextForRequestClearsPreApproval(t *testing.T) {
	wsDir := t.TempDir()
	base := &agent.ToolContext{
		SessionID:  "s-cap",
		CallID:     "outer-call-1",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: t.TempDir()},
		Permission: agent.PermissionAsk,
	}
	humanCalls := 0
	base.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		humanCalls++
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	rawIn := json.RawMessage(`{"path":"a.txt"}`)
	base.GrantPreApproval("outer-call-1", "write", rawIn)

	cloned := cloneToolContextForRequest(base, "outer-call-1", "")
	if cloned == nil {
		t.Fatal("cloned ToolContext must not be nil")
	}
	dec, err := cloned.Approve(context.Background(), agent.ApprovalRequest{
		CallID: "outer-call-1", ToolName: "write", ToolInput: rawIn, AllowAlways: true,
	})
	if err != nil || dec.Approved() || humanCalls != 1 {
		t.Fatalf("cloned ToolContext must not inherit outer preApproval: dec=%+v err=%v human=%d", dec, err, humanCalls)
	}
}
