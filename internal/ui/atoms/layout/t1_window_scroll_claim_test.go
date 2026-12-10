// t1_window_scroll_claim_test.go 验证 #011 T1 窗口根作用域托管 scrollClaimsByCtx：子树收起保活、双窗隔离与重开新态。
package layout

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestT1WindowScrollClaimScopeIsolationAndReopen(t *testing.T) {
	showSubtreeA := ui.NewSignal(true)
	var ctxA, ctxB *ui.Context

	ttA := ui.NewTester(func() {
		ctxA = ui.Current()
		BindWindowScrollClaim(ctxA)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showSubtreeA.Get, func() {
				NativeScroll("t1-scroll-a", nil, NativeScrollOptions{MaxHeight: 160}, func() {
					ui.Box().Style(s.Width(200), s.Height(360))
				})
			})
		})
	}, 320, 240)
	ttA.Frame()

	ttB := ui.NewTester(func() {
		ctxB = ui.Current()
		BindWindowScrollClaim(ctxB)
		NativeScroll("t1-scroll-b", nil, NativeScrollOptions{MaxHeight: 160}, func() {
			ui.Box().Style(s.Width(200), s.Height(360))
		})
	}, 320, 240)
	defer ttB.Close()
	ttB.Frame()

	rawA1, okA1 := scrollClaimsByCtx.Load(ctxA)
	rawB1, okB1 := scrollClaimsByCtx.Load(ctxB)
	if !okA1 || !okB1 {
		t.Fatalf("两窗根挂载后均应登记 scrollClaimsByCtx：okA=%v okB=%v", okA1, okB1)
	}
	claimA := rawA1.(*innerScrollClaim)
	claimB := rawB1.(*innerScrollClaim)
	if claimA == claimB {
		t.Fatal("两窗 A/B 必须持有独立的 innerScrollClaim 实例")
	}

	// 1. 窗 A 展开再收起滚动子树：窗 A 的窗口级条目仍存活且保持同一实例。
	nowA := ctxA.Now()
	evA := ui.ScrollEvent{DY: -18, Precise: true}
	claimA.mark(nowA, evA)

	showSubtreeA.Set(false)
	ttA.Frame()
	rawAAfterHide, okAAfterHide := scrollClaimsByCtx.Load(ctxA)
	if !okAAfterHide || rawAAfterHide.(*innerScrollClaim) != claimA {
		t.Fatalf("收起 A 的滚动子树不得释放窗口级归属：ok=%v same=%v", okAAfterHide, okAAfterHide && rawAAfterHide.(*innerScrollClaim) == claimA)
	}
	if !sharedScrollClaim(ctxA).matched(nowA, evA) {
		t.Fatal("收起滚动子树后 A 原有认领记录仍应有效")
	}

	// 再次展开 A 的滚动子树后仍复用同一窗口条目。
	showSubtreeA.Set(true)
	ttA.Frame()
	if rawA2, ok := scrollClaimsByCtx.Load(ctxA); !ok || rawA2.(*innerScrollClaim) != claimA {
		t.Fatalf("重新展开 A 的滚动子树后应复用同一窗口条目：ok=%v", ok)
	}

	// 2. 关闭窗 A：仅释放 A 的条目，窗 B 条目与滚动认领不受影响。
	ttA.Close()
	if _, stillA := scrollClaimsByCtx.Load(ctxA); stillA {
		t.Fatal("关闭窗 A 后 scrollClaimsByCtx 应立即释放 A 的条目")
	}
	rawBAfterCloseA, okBAfterCloseA := scrollClaimsByCtx.Load(ctxB)
	if !okBAfterCloseA || rawBAfterCloseA.(*innerScrollClaim) != claimB {
		t.Fatalf("关闭窗 A 不得影响窗 B 的条目：ok=%v", okBAfterCloseA)
	}
	nowB := ctxB.Now()
	evB := ui.ScrollEvent{DY: 24, Precise: true}
	sharedScrollClaim(ctxB).mark(nowB, evB)
	if !sharedScrollClaim(ctxB).matched(nowB, evB) {
		t.Fatal("关闭窗 A 后窗 B 滚动认领应继续正常工作")
	}

	// 3. 重开新窗 A2：获得独立的新条目（不含旧 A 认领痕迹），关闭后同样释放。
	var ctxA2 *ui.Context
	ttA2 := ui.NewTester(func() {
		ctxA2 = ui.Current()
		BindWindowScrollClaim(ctxA2)
		NativeScroll("t1-scroll-a2", nil, NativeScrollOptions{MaxHeight: 160}, func() {
			ui.Box().Style(s.Width(200), s.Height(360))
		})
	}, 320, 240)
	ttA2.Frame()
	rawA2, okA2 := scrollClaimsByCtx.Load(ctxA2)
	if !okA2 {
		t.Fatal("重开新窗 A2 应登记新的 scrollClaimsByCtx 条目")
	}
	claimA2 := rawA2.(*innerScrollClaim)
	if claimA2 == claimA || claimA2 == claimB {
		t.Fatal("重开新窗 A2 必须获得全新的 innerScrollClaim 实例")
	}
	if claimA2.matched(nowA, evA) {
		t.Fatal("重开新窗 A2 不得继承旧窗 A 的认领状态")
	}
	ttA2.Close()
	if _, stillA2 := scrollClaimsByCtx.Load(ctxA2); stillA2 {
		t.Fatal("关闭重开窗 A2 后应释放其 scrollClaimsByCtx 条目")
	}
}
