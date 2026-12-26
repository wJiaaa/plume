// signals_test.go 验证 UISignals.Batch 的嵌套可重入、去重保序、全量混合通知与 panic 安全复位。
package kit

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestUISignalsBatchOrderDedupNestingAndPanicReset(t *testing.T) {
	var sigs UISignals
	var seen []UIDomain

	tt := ui.NewTester(func() {
		first := true
		ui.Watch(func() uint64 { return sigs.Watch(DomainOverlays) }, func(_, _ uint64) {
			if first {
				first = false
				return
			}
			seen = append(seen, DomainOverlays)
		})
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	// 1. 嵌套 Batch 合并去重且外层退出前不提前刷出。
	sigs.Batch(func() {
		sigs.Notify(DomainOverlays)
		sigs.Batch(func() {
			sigs.Notify(DomainOverlays)
			if len(seen) != 0 {
				t.Fatalf("内层 Batch 尚未结束不应提前刷出，seen=%v", seen)
			}
		})
		if len(seen) != 0 {
			t.Fatalf("外层 Batch 尚未结束不应提前刷出，seen=%v", seen)
		}
		sigs.Notify(DomainOverlays)
	})
	wantOrder := []UIDomain{DomainOverlays}
	if !slices.Equal(seen, wantOrder) {
		t.Fatalf("Batch 应去重且外层结束时仅刷出一次：want=%v got=%v", wantOrder, seen)
	}

	// 2. 先具名通知再无参全量通知：每域仅刷一次。
	seen = nil
	var bus2 UISignals
	var seen2 []UIDomain
	tt2 := ui.NewTester(func() {
		first := true
		ui.Watch(func() uint64 { return bus2.Watch(DomainOverlays) }, func(_, _ uint64) {
			if first {
				first = false
				return
			}
			seen2 = append(seen2, DomainOverlays)
		})
	}, 320, 200)
	defer tt2.Close()
	tt2.Frame()
	bus2.Batch(func() {
		bus2.Notify(DomainOverlays)
		bus2.Notify()
	})
	if bus2.sigs[DomainOverlays] == nil || bus2.sigs[DomainOverlays].Peek() != 1 {
		t.Fatalf("混合具名与全量 Notify 应仅递增该域一次，got=%v", bus2.sigs[DomainOverlays])
	}
	if len(seen2) != 1 || seen2[0] != DomainOverlays {
		t.Fatalf("混合具名与全量 Notify 应保序且每域仅刷一次：seen=%v", seen2)
	}

	// 3. Batch 内 panic 时 defer 仍安全复位 batchDepth，后续 Notify 正常生效。
	seen = nil
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("预期捕获 Batch 内测试 panic")
			}
		}()
		sigs.Batch(func() {
			sigs.Notify(DomainOverlays)
			panic("boom")
		})
	}()
	if !slices.Equal(seen, []UIDomain{DomainOverlays}) {
		t.Fatalf("panic 退出 Batch 后已入队通知仍应经 defer 刷出：seen=%v", seen)
	}
	seen = nil
	sigs.Notify(DomainOverlays)
	if !slices.Equal(seen, []UIDomain{DomainOverlays}) {
		t.Fatalf("panic 复位后后续 Notify 应立即生效，seen=%v", seen)
	}
}
