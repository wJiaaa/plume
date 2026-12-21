// state_scroll_test.go 验证 workflow 状态包中 *ui.ScrollState 惰性初始化/安全复位与 RowHandles 槽位初始化。
package workflow

import (
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/filechanges"
)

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

func TestDeliveryCachePrewarmedLifecycle(t *testing.T) {
	cache := NewDeliveryCache()
	refs1 := []*llm.FileChangeRef{{IDs: []string{"id-1"}, Paths: []string{"a.go"}}}
	refs2 := []*llm.FileChangeRef{{IDs: []string{"id-2"}, Paths: []string{"b.go"}}}

	ck1, sig1 := DeliverySignature("s1", "/ws", 0, refs1)
	if ck1 == "" || sig1 == "" {
		t.Fatalf("期望非空内容键与签名，got ck=%q sig=%q", ck1, sig1)
	}
	sum1 := filechanges.Summary{Files: []filechanges.ChangedFile{{DisplayPath: "a.go", Added: 3}}}
	cache.StorePrewarmed("s1", ck1, sig1, sum1)

	if !cache.HasFreshPrewarmed(ck1, sig1) {
		t.Fatal("写入预热摘要后同修订签名应判定为新鲜命中")
	}
	// 即使 Revision 递增，内容键仍应能非破坏式命中以供首帧占位渲染。
	ck1Rev1, sig1Rev1 := DeliverySignature("s1", "/ws", 1, refs1)
	if ck1Rev1 != ck1 || sig1Rev1 == sig1 {
		t.Fatalf("Revision 变化应保持内容键一致且更新签名：ck=(%q,%q) sig=(%q,%q)", ck1, ck1Rev1, sig1, sig1Rev1)
	}
	if cache.HasFreshPrewarmed(ck1Rev1, sig1Rev1) {
		t.Fatal("Revision 递增后不应再判定为新鲜签名")
	}
	got1, ok := cache.LookupPrewarmed(ck1Rev1)
	if !ok || len(got1.Summary.Files) != 1 || got1.Summary.Files[0].DisplayPath != "a.go" {
		t.Fatalf("内容键查询应非破坏式返回旧预热摘要：ok=%v got=%+v", ok, got1)
	}
	if _, okAgain := cache.LookupPrewarmed(ck1Rev1); !okAgain {
		t.Fatal("LookupPrewarmed 不应消费删除缓存（需兼容分屏与独立副窗）")
	}

	// 同会话新回合写入预热后应驱逐旧回合预热条目。
	ck2, sig2 := DeliverySignature("s1", "/ws", 1, refs2)
	cache.StorePrewarmed("s1", ck2, sig2, filechanges.Summary{Files: []filechanges.ChangedFile{{DisplayPath: "b.go"}}})
	if _, stillOld := cache.LookupPrewarmed(ck1); stillOld {
		t.Fatal("同会话新回合预热应驱逐旧回合预热缓存")
	}
	if !cache.HasFreshPrewarmed(ck2, sig2) {
		t.Fatal("新回合预热条目应保留")
	}

	cache.CleanupSession("s1", "")
	if _, stillExists := cache.LookupPrewarmed(ck2); stillExists {
		t.Fatal("CleanupSession 应同步清除该会话预热摘要")
	}
}
