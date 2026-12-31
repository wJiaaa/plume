// viewport_test.go 验证 viewport 子包的停靠栏单调交接、窗口几何计算、回合锚定收窄与零响应式违例不变量。
package viewport

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func assertCleanViewportReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到未追踪信号读取 Untracked=%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到静态副作用 StaticEffects=%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到构建期写信号 OwnedWrites=%v", got)
	}
}

func TestDockHandoverMonotonicWidth(t *testing.T) {
	const laneW float32 = 280
	const targetPanelW float32 = 420
	prevTotal := float32(-1)
	for step := 0; step <= 20; step++ {
		prog := float32(step) / 20
		curPanelW := targetPanelW * prog
		eff := ComputeEffectiveDockLayout(dockHandoverYield, laneW, 1, false, pane.PanelHandoverState{
			Active:        true,
			PanelOpen:     true,
			CurPanelW:     curPanelW,
			TargetPanelW:  targetPanelW,
			PanelProgress: prog,
		})
		total := curPanelW + eff.Width
		if prevTotal >= 0 && total < prevTotal-0.6 {
			t.Fatalf("开面板让位总宽出现回缩：step=%d prev=%.2f cur=%.2f (panel=%.2f dock=%.2f)", step, prevTotal, total, curPanelW, eff.Width)
		}
		prevTotal = total
	}
}

func TestViewportGeometryAndQuestionBounds(t *testing.T) {
	if got := BottomPadding(false, 0, 0, 800); got != BottomInset {
		t.Fatalf("非悬浮模式底边距应为 %.1f，实际 %.1f", BottomInset, got)
	}
	if got := BottomPadding(true, 120, 100, 800); math.Abs(float64(got-(120+FloatingComposerGap))) > 0.5 {
		t.Fatalf("悬浮模式底边距异常：got=%.1f", got)
	}
	start, end := QuestionWindowBounds(25, 10)
	if end-start != QuestionNavLimit || start < 0 || end > 25 {
		t.Fatalf("提问导航窗口区间异常：[%d,%d)", start, end)
	}
	if got := SessionSwitchDir([]session.Summary{{ID: "a"}, {ID: "b"}}, "a", "b"); got != 1 {
		t.Fatalf("下切方向应为 +1，实际 %d", got)
	}
}

func TestViewportReactiveComponentsClean(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SetComposerDockH(116)
	scroll := ui.NewScrollState()
	a := &state.App{}
	vp := &statetranscript.TranscriptViewport{}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		_ = SmoothDockHeight(cp, true, func() bool { return false })
		_ = SmoothApprovalBottom(cp, func() bool { return false })
		_ = NewJumpFlashTracker(vp)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildBackToBottom(a, "vp-back-bottom", scroll, nil, nil)
		})
	}, 640, 400)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(24 * time.Millisecond)
	assertCleanViewportReactive(t, tt)
}

func TestReleaseFollowPreservesNativeWheelGlideAndCancelsProgrammaticScroll(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	scroll := ui.NewScrollState()
	vp := &statetranscript.TranscriptViewport{ScrollState: scroll}
	followReleased := ui.NewSignal(false)
	userDragging := ui.NewSignal(false)
	var releaseGen uint64
	var listEl *ui.ListElement[statetranscript.TranscriptItem, string]

	items := make([]statetranscript.TranscriptItem, 40)
	for i := range items {
		items[i] = statetranscript.TranscriptItem{Key: "row-" + string(rune('a'+i%26)) + "-" + string(rune('0'+i/10)) + string(rune('0'+i%10))}
	}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		wrap := ui.Box().Key("vp-rel-wrap").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
		wrap.Children(func() {
			listEl = ui.List(
				func() []statetranscript.TranscriptItem { return items },
				func(it statetranscript.TranscriptItem) string { return it.Key },
				func(it statetranscript.TranscriptItem, _ ui.ListRow) {
					ui.Box().Key(it.Key).Style(s.Width(s.Fill), s.Height(50)).Label(it.Key)
				},
			).Overscan(2).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
			listEl.TrackScroll(scroll).Scrollbars(false)
			kit.AttachFollowListPhysics(
				"vp-rel-list", wrap, listEl.Element, scroll, userDragging, 4, nil, nil,
				func() {
					ReleaseFollow(vp, listEl, followReleased, &releaseGen, nil, nil)
				},
			)
		})
	}, 420, 320)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	anchorKey := items[37].Key
	before, ok := tt.Find(anchorKey)
	if !ok {
		t.Fatalf("未找到底部参考行 %s", anchorKey)
	}

	// 连发两齿向上外接鼠标滚轮，每齿均触发 ReleaseFollow，但无程序化滚动时绝不可掐断原生滚轮滑行累积。
	tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -80, false, 0)
	tt.Advance(32 * time.Millisecond)
	tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -80, false, 0)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()

	after, ok := tt.Find(anchorKey)
	if !ok {
		t.Fatalf("两齿上滚 160px 后参考行 %s 不应丢失", anchorKey)
	}
	moved := after.Y - before.Y
	if moved < 145 || moved > 175 {
		t.Fatalf("连续滚轮触发 ReleaseFollow 不得中断 MyGo 原生滑行累积：want≈160 got=%.1f", moved)
	}
	if !followReleased.Peek() || releaseGen < 2 {
		t.Fatalf("向上滚轮后应保持跟底释放并递增代际号：released=%v gen=%d", followReleased.Peek(), releaseGen)
	}

	// 启动程序化回底动画后调用 ReleaseFollow 必须立刻取消程序化滑行。
	vp.Returning = true
	listEl.ScrollTo(len(items)-1, s.End, ui.Smooth)
	tt.Frame()
	ReleaseFollow(vp, listEl, followReleased, &releaseGen, nil, nil)
	tt.Frame()
	if vp.Returning || scroll.Scrolling() {
		t.Fatalf("程序化回底期间 ReleaseFollow 必须立即中止滑行：returning=%v scrolling=%v", vp.Returning, scroll.Scrolling())
	}
	assertCleanViewportReactive(t, tt)
}

func TestScrollbarDragReleaseAtBottomRearmsFollowEnd(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	scroll := ui.NewScrollState()
	followReleased := ui.NewSignal(false)
	userDragging := ui.NewSignal(false)
	var listEl *ui.ListElement[statetranscript.TranscriptItem, string]

	initItems := make([]statetranscript.TranscriptItem, 30)
	for i := range initItems {
		initItems[i] = statetranscript.TranscriptItem{Key: "drag-row-" + string(rune('a'+i%26)) + "-" + string(rune('0'+i/10))}
	}
	itemsSig := ui.NewSignalFunc(initItems, nil)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		listEl = ui.List(
			itemsSig.Get,
			func(it statetranscript.TranscriptItem) string { return it.Key },
			func(it statetranscript.TranscriptItem, _ ui.ListRow) {
				ui.Box().Key(it.Key).Style(s.Width(s.Fill), s.Height(40)).Label(it.Key)
			},
		).Overscan(2).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
		listEl.TrackScroll(scroll).Scrollbars(false)
		ui.Watch(func() [4]float32 {
			y, maxY := scroll.Y(), scroll.MaxY()
			drag := float32(0)
			if userDragging.Get() {
				drag = 1
			}
			return [4]float32{y, maxY, 0, drag}
		}, func(cur, prev [4]float32) {
			if cur[3] != 0 {
				listEl.HoldPlace()
				return
			}
			dragReleased := prev[3] != 0 && cur[3] == 0
			RearmFollowAtBottom(listEl, followReleased, true, cur[1]-cur[0], cur[0], prev[0], dragReleased)
		})
	}, 360, 240)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 模拟用户按下滚动条拖拽脱离跟底，拖至最底端后再松手。
	userDragging.Set(true)
	followReleased.Set(true)
	tt.Frame()
	scroll.ScrollTo(0, scroll.MaxY())
	tt.Frame()
	userDragging.Set(false)
	tt.Frame()

	if followReleased.Peek() {
		t.Fatal("滚动条拖回底部松手后应清除 followReleasedSig")
	}

	// 追加新行后列表必须重新自动跟底，证明 FollowEnd 已被重新武装。
	next := append(append([]statetranscript.TranscriptItem(nil), initItems...), statetranscript.TranscriptItem{Key: "drag-row-appended"})
	itemsSig.Set(next)
	tt.Frame()
	tt.Frame()
	if !ui.Untrack(listEl.AtEnd) {
		t.Fatalf("拖底松手后追加新行必须保持跟底，y=%.1f maxY=%.1f", scroll.Y(), scroll.MaxY())
	}
	assertCleanViewportReactive(t, tt)
}
