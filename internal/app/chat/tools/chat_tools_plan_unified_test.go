// chat_tools_plan_unified_test.go 验证子窗格/拍档群聊计划审批卡直连 UnifiedPlanManager，
// 在批准与修订路径完整带回右侧节点编辑与批注（RevisedPlan 与 RevisionDiff），不发生静默丢失。
package tools

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

func TestPlanApprovalCardCarriesUnifiedPlanEditsOnApproveAndRevise(t *testing.T) {
	setup := func(sid, reqID string) (*state.App, *state.PendingApproval, *Host, *statewf.PlanReply) {
		a := &state.App{CurrentID: sid}
		a.AgentRuntime.Workflow.EnsureInit()
		payload := &statewf.PlanPayload{
			Title: "群聊协同方案",
			Goal:  "统一计划审批单轨",
			Plan:  "# 统一计划审批单轨\n\n1. 更新计划卡\n",
			Steps: []workflow.PlanStep{
				{ID: "step-1", Title: "更新计划卡"},
			},
		}
		a.AgentRuntime.Workflow.Plans.LoadDraftFromPayload(sid, reqID, "", "", payload)
		pa := &state.PendingApproval{
			Kind:        statewf.RequestKindPlan,
			Req:         agent.ApprovalRequest{ID: reqID, SessionID: sid, Title: "群聊协同方案"},
			PlanPayload: payload,
			ExpiresAt:   time.Now().Add(15 * time.Minute),
		}
		var got statewf.PlanReply
		h := &Host{Deps: Deps{
			ResolvePlanApproval: func(_ string, reply statewf.PlanReply) {
				got = reply
			},
		}}
		return a, pa, h, &got
	}

	p := theme.Compute(false, s.Hex("#3b82f6"), 0)

	t.Run("approve_carries_revised_plan_and_diff", func(t *testing.T) {
		a, pa, h, got := setup("sess-partner-approve", "req-partner-approve")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "sess-partner-approve"

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			BuildPlanApprovalCardFor(a, h, cp, pa, 0)
		}, 760, 560)
		defer tt.Close()
		tt.Frame()

		// 模拟用户在右侧计划面板编辑节点标题、详案与批注。
		a.AgentRuntime.Workflow.Plans.RenameStep("sess-partner-approve", "step-1", "更新拍档群聊计划卡")
		a.AgentRuntime.Workflow.Plans.UpdateStepDetail("sess-partner-approve", "step-1", "    keepIndent()\n补齐单轨测试", []string{"chat_tools_plan.go"}, "必须保留右侧编辑")
		tt.Frame()

		if err := tt.Click("接受"); err != nil {
			t.Fatalf("点击接受失败: %v (texts=%q)", err, tt.Texts())
		}
		tt.Frame()

		if !got.Accept || got.Action != workflow.PlanDecisionApprove {
			t.Fatalf("批准决策应为 PlanDecisionApprove，got=%+v", *got)
		}
		if got.RevisedPlan == nil || len(got.RevisedPlan.Steps) != 1 || got.RevisedPlan.Steps[0].Title != "更新拍档群聊计划卡" {
			t.Fatalf("批准必须携带右侧最新 RevisedPlan，got=%+v", got.RevisedPlan)
		}
		if len(got.RevisedPlan.Steps[0].Comments) != 1 || got.RevisedPlan.Steps[0].Comments[0] != "必须保留右侧编辑" {
			t.Fatalf("批准必须携带右侧节点批注，got=%+v", got.RevisedPlan.Steps[0].Comments)
		}
		if got.RevisionDiff == nil || !got.RevisionDiff.HasChanges() || len(got.RevisionDiff.RenamedSteps) != 1 {
			t.Fatalf("批准必须携带结构化 RevisionDiff，got=%+v", got.RevisionDiff)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("revise_uses_keep_planning_with_unified_edits_without_extra_text", func(t *testing.T) {
		a, pa, h, got := setup("sess-partner-revise", "req-partner-revise")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "sess-partner-revise"

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			BuildPlanApprovalCardFor(a, h, cp, pa, 0)
		}, 760, 560)
		defer tt.Close()
		tt.Frame()

		// 仅在右侧 UnifiedPlan 添加节点批注，不在左卡修订框打字。
		a.AgentRuntime.Workflow.Plans.UpdateStepComments("sess-partner-revise", "step-1", []string{"增加跨窗隔离验证"})
		tt.Frame()

		if err := tt.Click("修改…"); err != nil {
			t.Fatalf("点击修改按钮失败: %v (texts=%q)", err, tt.Texts())
		}
		tt.Frame()
		if err := tt.Click("修订"); err != nil {
			t.Fatalf("右侧已有 UnifiedPlan 批注时修订按钮应可提交，err=%v (texts=%q)", err, tt.Texts())
		}
		tt.Frame()

		if got.Accept || got.Action != workflow.PlanDecisionKeepPlanning {
			t.Fatalf("带 UnifiedPlan 编辑的修订应走 PlanDecisionKeepPlanning，got=%+v", *got)
		}
		if got.RevisedPlan == nil || len(got.RevisedPlan.Steps[0].Comments) != 1 || got.RevisedPlan.Steps[0].Comments[0] != "增加跨窗隔离验证" {
			t.Fatalf("修订必须携带右侧 RevisedPlan 节点批注，got=%+v", got.RevisedPlan)
		}
		if got.RevisionDiff == nil || len(got.RevisionDiff.DetailEdits) != 1 || got.RevisionDiff.DetailEdits[0].StepID != "step-1" || len(got.RevisionDiff.DetailEdits[0].CommentsAdded) != 1 || got.RevisionDiff.DetailEdits[0].CommentsAdded[0] != "增加跨窗隔离验证" {
			t.Fatalf("修订必须携带 RevisionDiff.DetailEdits.CommentsAdded，got=%+v", got.RevisionDiff)
		}
		assertCleanReactive(t, tt)
	})
}
