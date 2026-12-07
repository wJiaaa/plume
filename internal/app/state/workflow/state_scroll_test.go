// state_scroll_test.go 验证 workflow 状态包中 *ui.ScrollState 惰性初始化/安全复位与 RowHandles 槽位初始化。
package workflow

import "testing"

func TestWorkflowScrollStateAndRowHandles(t *testing.T) {
	cache := NewDeliveryCache()
	entry := cache.Entry("s1:1")
	if entry.RowHandles == nil {
		t.Fatal("DeliveryCache.Entry 应初始化非 nil RowHandles 映射")
	}

	var review ReviewPanelState
	review.ResetScroll()
	if review.Scroll == nil || review.ScrollState() != review.Scroll || review.Scroll.Y() != 0 {
		t.Fatal("ReviewPanelState.ResetScroll/ScrollState 应安全初始化非 nil ScrollState")
	}

	var plan PlanPanelState
	if sc := plan.ScrollState(); sc == nil || plan.Scroll != sc || sc.Y() != 0 {
		t.Fatal("PlanPanelState.ScrollState 应惰性初始化非 nil ScrollState")
	}
	plan.ResetScroll()
	if plan.Scroll.Y() != 0 {
		t.Fatal("PlanPanelState.ResetScroll 后 Y 应为 0")
	}

	var nilReview *ReviewPanelState
	if sc := nilReview.ScrollState(); sc == nil || sc.Y() != 0 {
		t.Fatal("nil ReviewPanelState.ScrollState 应安全返回非 nil ScrollState")
	}
	nilReview.ResetScroll()

	var nilPlan *PlanPanelState
	if sc := nilPlan.ScrollState(); sc == nil || sc.Y() != 0 {
		t.Fatal("nil PlanPanelState.ScrollState 应安全返回非 nil ScrollState")
	}
	nilPlan.ResetScroll()
}
