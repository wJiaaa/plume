// approve_decision_test.go 验证 ToolContext.ApproveDecision 返回精确裁决及永久授权、受保护请求降级与洋葱钩子不变量。
package agent

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/core/workspace"
)

func TestToolContextApproveDecisionAndInvariants(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	store := NewAlwaysAllowStore(dataDir)

	var nextDec ApprovalDecision
	humanCalls := 0
	tc := &ToolContext{
		SessionID:   "sess-dec",
		Scope:       workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission:  PermissionAuto,
		alwaysStore: store,
	}
	tc.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return nextDec, nil
	})

	// 1. DecisionAllowOnce 精确返回且不写入永久放行存储。
	nextDec = DecisionAllowOnce
	dec, err := tc.ApproveDecision(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:once",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec != DecisionAllowOnce || humanCalls != 1 {
		t.Fatalf("allow_once got (%q, %v) calls=%d", dec, err, humanCalls)
	}
	if store.Has(AlwaysAllowGrant{Subject: "op:once", Plugin: "com.example.p"}) {
		t.Fatal("DecisionAllowOnce must not persist to AlwaysAllowStore")
	}

	// 2. DecisionAlwaysAllow 精确返回、落盘并在次次调用直接命中缓存。
	nextDec = DecisionAlwaysAllow
	dec, err = tc.ApproveDecision(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:always",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec != DecisionAlwaysAllow || humanCalls != 2 {
		t.Fatalf("always_allow got (%q, %v) calls=%d", dec, err, humanCalls)
	}
	if !store.Has(AlwaysAllowGrant{Subject: "op:always", Plugin: "com.example.p"}) {
		t.Fatal("DecisionAlwaysAllow must persist to AlwaysAllowStore")
	}
	dec, err = tc.ApproveDecision(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:always",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec != DecisionAlwaysAllow || humanCalls != 2 {
		t.Fatalf("cached always_allow got (%q, %v) calls=%d, want DecisionAlwaysAllow without re-prompt", dec, err, humanCalls)
	}

	// 3. DecisionDeny 精确返回且 Approve 委托返回 false。
	nextDec = DecisionDeny
	dec, err = tc.ApproveDecision(ctx, ApprovalRequest{ToolName: "custom", Subject: "op:deny"})
	if err != nil || dec != DecisionDeny {
		t.Fatalf("deny got (%q, %v)", dec, err)
	}
	ok, err := tc.Approve(ctx, ApprovalRequest{ToolName: "custom", Subject: "op:deny"})
	if err != nil || ok {
		t.Fatalf("Approve deny got (%v, %v)", ok, err)
	}

	// 4. 受保护请求（提权/写 DataDir）或 AllowAlways=false 时，即使 approver 误返回 DecisionAlwaysAllow，
	// 也必须降级为 DecisionAllowOnce 且绝不写入 AlwaysAllowStore。
	nextDec = DecisionAlwaysAllow
	for _, tcCase := range []struct {
		name string
		req  ApprovalRequest
	}{
		{
			name: "escalation",
			req: ApprovalRequest{
				ToolName: "process.escalate", Subject: "esc:1", Plugin: "com.example.p",
				AllowAlways: true, IsEscalation: true,
			},
		},
		{
			name: "datadir-write",
			req: ApprovalRequest{
				ToolName: "write", Subject: "data:1", Plugin: "com.example.p",
				DiffPath: filepath.Join(dataDir, "prefs.json"), AllowAlways: true,
			},
		},
		{
			name: "allow-always-false",
			req: ApprovalRequest{
				ToolName: "custom", Subject: "noalways:1", Plugin: "com.example.p",
				AllowAlways: false,
			},
		},
		{
			name: "empty-subject",
			req: ApprovalRequest{
				ToolName: "custom", Subject: "", Plugin: "com.example.p",
				AllowAlways: true,
			},
		},
	} {
		gotDec, gotErr := tc.ApproveDecision(ctx, tcCase.req)
		if gotErr != nil || gotDec != DecisionAllowOnce {
			t.Fatalf("%s: ApproveDecision = (%q, %v), want DecisionAllowOnce", tcCase.name, gotDec, gotErr)
		}
		if tcCase.req.Subject != "" && store.Has(AlwaysAllowGrant{Subject: tcCase.req.Subject, Plugin: tcCase.req.Plugin}) {
			t.Fatalf("%s: downgraded decision must not persist to AlwaysAllowStore", tcCase.name)
		}
	}

	// 5. 内层 Order >= 1000 钩子收紧为 deny 时，最终裁决为 DecisionDeny 且不得写入 AlwaysAllowStore。
	reg := NewRegistry()
	reg.RegisterPluginHook("p.tighten", Hook{
		Name:  "tighten-deny",
		Order: DefaultApprovalHookOrder + 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveDeny}, nil
		},
	})
	tc.SetRegistry(reg)
	nextDec = DecisionAlwaysAllow
	dec, err = tc.ApproveDecision(ctx, ApprovalRequest{
		ToolName: "custom", Subject: "tighten:1", Plugin: "com.example.p", AllowAlways: true,
	})
	if err != nil || dec != DecisionDeny {
		t.Fatalf("post-hook deny got (%q, %v), want DecisionDeny", dec, err)
	}
	if store.Has(AlwaysAllowGrant{Subject: "tighten:1", Plugin: "com.example.p"}) {
		t.Fatal("post-hook denied request must not persist to AlwaysAllowStore")
	}
}
