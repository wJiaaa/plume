// model_picker_signals_test.go 验证泛型 ModelPickerSignals 的零值默认筛选、响应式信号保活与 onOpenChanged 回调契约。
package kit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

type testRailPick string

func TestModelPickerSignalsReactiveAndResetPreservesPointers(t *testing.T) {
	var sigs ModelPickerSignals[testRailPick]
	if sigs.IsOpen() || sigs.Query() != "" || sigs.Pick() != "all" || sigs.Active() != 0 || sigs.Keyed() {
		t.Fatalf("零值读取异常：open=%v query=%q pick=%q active=%d keyed=%v",
			sigs.IsOpen(), sigs.Query(), sigs.Pick(), sigs.Active(), sigs.Keyed())
	}

	openChanges := 0
	sigs.SetOnOpenChanged(func() { openChanges++ })

	openPtr := sigs.OpenSignal()
	queryPtr := sigs.QuerySignal()

	var (
		gotOpen      bool
		gotQuery     string
		gotPick      testRailPick
		gotActive    int
		gotKeyed     bool
		gotCollapsed bool
		gotColRev    uint64
	)
	tt := ui.NewTester(func() {
		ui.DynamicOn(sigs.WatchOpen, func(v bool) { gotOpen = v })
		ui.DynamicOn(sigs.WatchQuery, func(v string) { gotQuery = v })
		ui.DynamicOn(sigs.WatchPick, func(v testRailPick) { gotPick = v })
		ui.DynamicOn(sigs.WatchActive, func(v int) { gotActive = v })
		ui.DynamicOn(sigs.WatchKeyed, func(v bool) { gotKeyed = v })
		ui.DynamicOn(func() bool { return sigs.WatchCollapsed("OpenAI") }, func(v bool) { gotCollapsed = v })
		ui.DynamicOn(sigs.WatchCollapseRev, func(v uint64) { gotColRev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if gotPick != "all" {
		t.Fatalf("初始 WatchPick 应为 all，got=%q", gotPick)
	}

	sigs.SetOpen(true)
	sigs.SetOpen(true) // 幂等重复设置不得再次触发回调
	sigs.SetQuery("claude")
	sigs.SetPick("anthropic")
	sigs.SetActive(3, true)
	sigs.SetCollapsed("OpenAI", true)
	tt.Frame()

	if openChanges != 1 || !gotOpen || gotQuery != "claude" || gotPick != "anthropic" || gotActive != 3 || !gotKeyed || !gotCollapsed || gotColRev != 1 {
		t.Fatalf("写入后响应式状态异常：openChanges=%d open=%v query=%q pick=%q active=%d keyed=%v collapsed=%v colRev=%d",
			openChanges, gotOpen, gotQuery, gotPick, gotActive, gotKeyed, gotCollapsed, gotColRev)
	}

	// 空筛选值归一为 "all"。
	sigs.SetPick("")
	tt.Frame()
	if gotPick != "all" || sigs.Pick() != "all" {
		t.Fatalf("空筛选应归一为 all，got watch=%q peek=%q", gotPick, sigs.Pick())
	}

	// Close 原地清态、复位滚动位置、保留折叠分组、保留信号指针且触发 onOpenChanged。
	scroll := sigs.EnsureScroll()
	if scroll == nil || sigs.EnsureScroll() != scroll {
		t.Fatal("EnsureScroll 应惰性初始化并复用同一 ScrollState 实例")
	}
	scroll.ScrollTo(0, 48)
	sigs.SetPick("openai")
	sigs.Close()
	tt.Frame()
	if sigs.OpenSignal() != openPtr || sigs.QuerySignal() != queryPtr {
		t.Fatal("Close 不得替换底层信号指针")
	}
	if scroll.Y() != 0 {
		t.Fatalf("Close 应复位滚动位置至 0，got=%v", scroll.Y())
	}
	if openChanges != 2 || gotOpen || gotQuery != "" || gotPick != "all" || gotActive != 0 || gotKeyed || !gotCollapsed {
		t.Fatalf("Close 后状态异常：openChanges=%d open=%v query=%q pick=%q active=%d keyed=%v collapsed=%v",
			openChanges, gotOpen, gotQuery, gotPick, gotActive, gotKeyed, gotCollapsed)
	}

	// 已关闭状态下再次 Close 不得误触发 onOpenChanged。
	sigs.Close()
	if openChanges != 2 {
		t.Fatalf("关闭态重复 Close 不应触发 onOpenChanged，got=%d", openChanges)
	}

	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("响应式诊断异常：untracked=%v writes=%v static=%v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}
