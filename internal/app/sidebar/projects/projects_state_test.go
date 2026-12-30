// projects_state_test.go 验证侧栏项目域告警去重签名与私有视图状态在 Host 重接线前后保活。
package projects

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/workspace/project"
)

func TestHostNoticeSigsAndViewStatePreserveAcrossRewire(t *testing.T) {
	a := &state.App{}
	prev := &Host{}
	prev.ViewState().SetShownCount("p1", 25)
	branchScroll := prev.ViewState().BranchMenuScroll()

	cfg := project.ProjectConfig{Refused: []string{"permission_mode"}}
	newView(a, prev).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 1 {
		t.Fatalf("首次命中告警配置应弹出 1 条 warning Toast，实际=%d", len(a.PendingToasts))
	}

	next := &Host{}
	next.PreserveRuntimeStateFrom(prev)
	if next.ViewState() != prev.ViewState() {
		t.Fatalf("重接线后 ViewState 应复用原指针：want=%p got=%p", prev.ViewState(), next.ViewState())
	}
	if got := next.ViewState().ShownCount("p1", 5); got != 25 {
		t.Fatalf("重接线后项目分页计数不应丢失：want=25 got=%d", got)
	}
	if got := next.ViewState().BranchMenuScroll(); got != branchScroll {
		t.Fatalf("重接线后分支弹层滚动状态实例不应丢失：want=%p got=%p", branchScroll, got)
	}

	// 重接线后相同配置不得重复刷屏，ResetNoticeSigs 后应恢复首进提醒。
	newView(a, next).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 1 {
		t.Fatalf("重接线后相同告警签名不应重复弹 Toast，实际=%d", len(a.PendingToasts))
	}
	next.ViewState().ResetNoticeSigs()
	newView(a, next).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 2 {
		t.Fatalf("ResetNoticeSigs 后应重新提醒，实际=%d", len(a.PendingToasts))
	}
}
