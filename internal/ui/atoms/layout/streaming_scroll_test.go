// streaming_scroll_test.go 验证 L2 滚动物理与 Overlay 滚动条在流式增长下的行为：
// 1. 拖拽滑块与外接滚轮滑行绝不双调 ScrollTo 触发双重布局；
// 2. 外接鼠标滚轮 150ms 滑行在虚拟列表流式增长与行高重测期间绝不被误杀腰斩；
// 3. 流式输出高度暴涨期间拖拽滑块零比例漂移、零反拉、手停住滑块与视口纹丝不动、松手不跳回；
// 4. 右缘热区首次悬停即刻挂载交互节点，消除伸手抓空；点击上方轨道翻页不被吸回。
package layout

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func buildStreamingListHarness(t *testing.T, key string, initRows int) (
	*ui.Tester, *ui.ScrollState, *ui.Signal[float32], **ui.ListElement[int, int], func() *scrollPhysicsDriver, *int, *bool,
) {
	t.Helper()
	st := ui.NewScrollState()
	rows := make([]int, initRows)
	for i := range rows {
		rows[i] = i
	}
	tailHSig := ui.NewSignal(float32(60))
	var listEl *ui.ListElement[int, int]
	getDrv := captureScrollDriver(t, key)
	dragCallbacks := 0
	draggingNow := false
	p := testLayoutPalette(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		wrap := ui.Box().Key(key+"-wrap").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
		wrap.Children(func() {
			listEl = ui.List(
				func() []int { return rows },
				func(id int) int { return id },
				func(id int, _ ui.ListRow) {
					// 交替不同行高并携带可追踪标签，覆盖真实变高虚拟列表重测与锚点屏幕位置观测。
					h := float32(44 + (id%5)*14)
					if id == initRows-1 {
						ui.Box().Key(fmt.Sprintf("stream-tail-%d", id)).Style(
							s.Width(s.Fill),
							s.Height(func() s.Length { return s.Px(tailHSig.Get()) }),
						).Label(fmt.Sprintf("ROW-%02d", id)).Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(16))
						})
						return
					}
					ui.Column().Key(fmt.Sprintf("stream-row-%d", id)).Style(s.Width(s.Fill), s.Height(h)).Label(fmt.Sprintf("ROW-%02d", id)).Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(12))
						ui.Box().Style(s.Width(s.Fill), s.Height(12))
					})
				},
			).Overscan(2).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
			listEl.TrackScroll(st).Scrollbars(false)
			AttachNativeListPhysics(key, wrap, listEl.Element, st, NativeScrollOptions{
				TopInset:    4,
				BottomInset: func() float32 { return 4 },
				OnScrollEvent: func(ev ui.ScrollEvent) {
					if ev.DY < 0 && listEl != nil {
						listEl.HoldPlace()
					}
				},
				OnUserDrag: func() {
					dragCallbacks++
					if listEl != nil {
						listEl.HoldPlace()
					}
				},
				OnDragState: func(on bool) {
					draggingNow = on
				},
			})
		})
	}, 420, 320)
	tt.Frame()
	tt.Frame()
	return tt, st, tailHSig, &listEl, getDrv, &dragCallbacks, &draggingNow
}

// TestStreamingWheelGlideNotKilledByStreamingGrowthAndRemeasure 验证外接鼠标滚轮 150ms 原生滑行
// 在流式末行暴涨 + 上方不等高行重测期间持续推进不被中断，且显式程序化 ScrollTo 动画仍可合法打断。
func TestStreamingWheelGlideNotKilledByStreamingGrowthAndRemeasure(t *testing.T) {
	tt, st, tailHSig, listPtr, _, _, _ := buildStreamingListHarness(t, "stream-wheel-012", 40)
	if *listPtr == nil {
		t.Fatal("虚拟列表未挂载")
	}
	if !(*listPtr).AtEnd() {
		t.Fatalf("初始 FollowEnd 列表应在底端：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
	}

	// 记录底部视口内一个稳定历史行（ROW-36）的屏幕纵坐标，用真实像素平移量化向上滚动距离，
	// 不受变高虚拟列表上方未测量行估算均值变化干扰。
	anchorBefore, ok := tt.Find("ROW-36")
	if !ok {
		t.Fatal("未找到初始可见锚点行 ROW-36")
	}

	// 发送一格向上外接鼠标滚轮（Precise=false），同时在后续每一帧持续模拟流式末行长高。
	tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -140, false, 0)
	anchorF1, ok := tt.Find("ROW-36")
	if !ok {
		t.Fatal("首帧后 ROW-36 应仍在视口内")
	}
	movedF1 := anchorF1.Y - anchorBefore.Y
	if movedF1 >= 130 {
		t.Fatalf("外接鼠标滚轮不应在首帧一次性瞬跳到位：movedF1=%.1f", movedF1)
	}

	prevAnchorY := anchorF1.Y
	movingFrames := 0
	for frame := 0; frame < 12; frame++ {
		tailHSig.Set(tailHSig.Peek() + 36)
		tt.Frame()
		if cur, ok := tt.Find("ROW-36"); ok {
			if cur.Y-prevAnchorY > 0.5 {
				movingFrames++
			}
			prevAnchorY = cur.Y
		}
	}
	if movingFrames < 4 {
		t.Fatalf("流式增长期间 150ms 原生滚轮滑行被中途打断：仅推进 %d 帧（期望 >= 4）", movingFrames)
	}
	anchorAfter, ok := tt.Find("ROW-36")
	if !ok {
		t.Fatal("滑行结束后 ROW-36 应仍在可视区域内")
	}
	movedTotal := anchorAfter.Y - anchorBefore.Y
	if movedTotal < 120 || movedTotal-movedF1 < 60 {
		t.Fatalf("外接鼠标滚轮 150ms 滑行位移被腰斩：movedF1=%.1f movedTotal=%.1f（期望总上滚 >= 120 且首帧后继续推进 >= 60）", movedF1, movedTotal)
	}
	if (*listPtr).AtEnd() {
		t.Fatalf("向上滚轮回看后列表不应被 FollowEnd 吸回底部：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
	}

	// 滑行结束后继续流式暴涨 10 帧，锚点行屏幕纵坐标必须纹丝不动。
	settledY := anchorAfter.Y
	for range 10 {
		tailHSig.Set(tailHSig.Peek() + 50)
		tt.Frame()
		if cur, ok := tt.Find("ROW-36"); ok && abs32(cur.Y-settledY) > 1.0 {
			t.Fatalf("滑行结束后流式输出导致画面漂移或反拉：settledY=%.1f curY=%.1f", settledY, cur.Y)
		}
	}

	// 验证显式程序化 ScrollTo 动画仍可合法打断正在进行的原生滚轮滑行并回到底部。
	tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -120, false, 0)
	tt.Frame()
	yBeforeCancel := st.Y()
	st.ScrollTo(0, st.MaxY(), ui.Animation{Duration: 200 * time.Millisecond, Ease: easeOut})
	for range 16 {
		tt.Frame()
	}
	if st.Y() <= yBeforeCancel+40 {
		t.Fatalf("外部程序化 ScrollTo 动画启动后必须打断向上滚轮滑行并向底端推进：before=%.1f after=%.1f MaxY=%.1f",
			yBeforeCancel, st.Y(), st.MaxY())
	}
	assertCleanReactive(t, tt)
}

// TestStreamingScrollbarImmediateGrabZeroMissAndNoRatioDrift 验证：
//  1. 鼠标移入右缘 1 帧后（无需等待 opacityAnim > 0.12）即可立即按下抓住滑块，零抓空且第 0 帧解绑跟底；
//  2. 流式输出导致 MaxY 暴涨期间，向上拖动滑块严格单调向上滚动（绝不因新 MaxY 反向往下拉），
//     停手按住滑块不动时视口锚点与视觉滑块均零漂移，松手后稳稳停在预期阅读位置。
func TestStreamingScrollbarImmediateGrabZeroMissAndNoRatioDrift(t *testing.T) {
	tt, st, tailHSig, listPtr, _, dragCallbacks, draggingNow := buildStreamingListHarness(t, "stream-drag-012", 36)
	listEl := *listPtr
	if listEl == nil || st.MaxY() < 400 {
		t.Fatalf("初始列表未就绪：MaxY=%.1f", st.MaxY())
	}

	// 先将鼠标停在内容区并等待滚动条彻底淡出隐藏（opacityAnim == 0）。
	tt.MoveTo(ui.Point{X: 100, Y: 100})
	for range 80 {
		tt.Advance(16 * time.Millisecond)
	}

	startMaxY := st.MaxY()
	startY := st.Y()
	m0 := computeOverlayBarMetrics(320, 4, 4, startY, startMaxY, 0)
	grabY := 4 + m0.thumbTop + m0.thumbH/2

	// 快手移入右缘（不调 Advance(64ms) 等淡入 > 0.12！）立即按下滑块。
	tt.MoveTo(ui.Point{X: 416, Y: grabY})
	tt.Press(ui.Point{X: 416, Y: grabY}, 0)
	if !*draggingNow || *dragCallbacks == 0 {
		t.Fatalf("移入右缘立即按下应零抓空并第 0 帧触发 OnUserDrag/OnDragState：dragging=%v callbacks=%d", *draggingNow, *dragCallbacks)
	}

	// 拖拽中同时让末行高度疯狂暴涨（每步 +260px，模拟高速流式输出使 MaxY 增长 > 2 倍）。
	// 观测可视区顶部行索引 firstVis，验证每一步向上拖动绝不反拉回底，且单调向上推进。
	prevFirst, _ := listEl.Visible()
	for step := 1; step <= 6; step++ {
		tailHSig.Set(tailHSig.Peek() + 260)
		targetWinY := grabY - float32(step*16)
		tt.MoveTo(ui.Point{X: 416, Y: targetWinY})
		curFirst, _ := listEl.Visible()
		if curFirst > prevFirst {
			t.Fatalf("流式暴涨中向上拖拽滑块第 %d 步发生向下反拉：prevFirst=%d curFirst=%d", step, prevFirst, curFirst)
		}
		prevFirst = curFirst
	}
	if prevFirst >= 28 {
		t.Fatalf("向上拖拽 96px 后应明显回看到更早历史行，got firstVis=%d", prevFirst)
	}

	// 停手按住滑块不动，继续流式暴涨 15 帧：顶部可见行屏幕纵坐标必须纹丝不动。
	anchorName := fmt.Sprintf("ROW-%02d", prevFirst+1)
	anchorRect, ok := tt.Find(anchorName)
	if !ok {
		t.Fatalf("未找到停手时可见锚点行 %s", anchorName)
	}
	for range 15 {
		tailHSig.Set(tailHSig.Peek() + 100)
		tt.Frame()
		curRect, ok := tt.Find(anchorName)
		if !ok || abs32(curRect.Y-anchorRect.Y) > 0.5 {
			t.Fatalf("按住滑块静止期间流式输出导致视口漂移：anchor=%s baseY=%.1f curY=%.1f ok=%v", anchorName, anchorRect.Y, curRect.Y, ok)
		}
	}

	// 松手后再继续流式暴涨 10 帧：必须稳稳停在用户松手位置，绝不反拉回底。
	tt.Release(ui.Point{X: 416, Y: grabY - 96})
	if *draggingNow {
		t.Fatal("松手后 dragging 状态必须清零")
	}
	for range 10 {
		tailHSig.Set(tailHSig.Peek() + 80)
		tt.Frame()
		curRect, ok := tt.Find(anchorName)
		if !ok || abs32(curRect.Y-anchorRect.Y) > 1.0 {
			t.Fatalf("松手后流式输出导致视口漂移或反拉：anchor=%s baseY=%.1f curY=%.1f ok=%v", anchorName, anchorRect.Y, curRect.Y, ok)
		}
	}
	if listEl.AtEnd() {
		t.Fatalf("向上拖拽离底松手后列表不应被拉回底部：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
	}
	assertCleanReactive(t, tt)
}

// TestStreamingSingleLayoutPassOnScrollAndDrag 验证通过 ScrollElement 执行拖拽滚动与外接滚轮滑行时，
// 绝不额外叠加 st.ScrollTo 触发单帧双重 v.layout()（利用 listEl.HoldRow 精确观测单帧 virtual.layout 执行次数）。
func TestStreamingSingleLayoutPassOnScrollAndDrag(t *testing.T) {
	tt, st, _, listPtr, _, _, _ := buildStreamingListHarness(t, "stream-layout-012", 40)
	if *listPtr == nil {
		t.Fatal("列表未挂载")
	}
	listEl := *listPtr
	layoutPasses := 0
	listEl.HoldRow(func() (int, float32, bool) {
		layoutPasses++
		return 0, 0, false
	})

	// 1. 测单帧滑块拖拽移动的 virtual.layout 次数：必须严格 == 1（旧双调 ScrollTo 会触发 == 2）。
	m := computeOverlayBarMetrics(320, 4, 4, st.Y(), st.MaxY(), 0)
	grabY := 4 + m.thumbTop + m.thumbH/2
	tt.MoveTo(ui.Point{X: 416, Y: grabY})
	tt.Press(ui.Point{X: 416, Y: grabY}, 0)
	layoutPasses = 0
	tt.MoveTo(ui.Point{X: 416, Y: grabY - 36})
	dragPasses := layoutPasses
	tt.Release(ui.Point{X: 416, Y: grabY - 36})
	if dragPasses != 1 {
		t.Fatalf("滑块拖拽单帧应只执行 1 次 virtual.layout()，实际=%d（疑似双调 ScrollTo）", dragPasses)
	}

	// 2. 测外接鼠标滚轮 150ms 滑行推进帧的 virtual.layout 次数：每帧必须严格 == 1。
	tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -140, false, 0)
	layoutPasses = 0
	tt.Frame()
	wheelPasses := layoutPasses
	if wheelPasses != 1 {
		t.Fatalf("外接鼠标滚轮滑行单帧应只执行 1 次 virtual.layout()，实际=%d（疑似双调 ScrollTo）", wheelPasses)
	}

	// 3. 反证探针灵敏度：故意双调 Element.ScrollTo + st.ScrollTo 跨未测量行，确认探针能抓到 == 2。
	tt.Advance(200 * time.Millisecond)
	target := max(float32(0), st.Y()-220)
	layoutPasses = 0
	listEl.Element.ScrollTo(0, target)
	st.ScrollTo(0, target)
	tt.Frame()
	if layoutPasses < 2 {
		t.Fatalf("双调 ScrollTo 对照基准预期触发 >=2 次 virtual.layout()，实际=%d", layoutPasses)
	}
	t.Logf("单帧 virtual.layout() 次数: thumbDrag=%d, wheelGlide=%d, doubleScrollToControl=%d", dragPasses, wheelPasses, layoutPasses)
	assertCleanReactive(t, tt)
}

// TestVirtualListWheelAcrossUnmeasuredTallRowsAndReducedMotion 验证虚拟列表在底部向上滚动进入
// 400px 未测量高行时（含正常动效与减弱动效），均走 MyGo 锚点相对推进而不按估算总高过冲跳位，
// 且连续同向两齿滚轮完整累加总位移。
func TestVirtualListWheelAcrossUnmeasuredTallRowsAndReducedMotion(t *testing.T) {
	runCase := func(t *testing.T, reduced bool) {
		t.Helper()
		st := ui.NewScrollState()
		rows := make([]int, 40)
		for i := range rows {
			rows[i] = i
		}
		var listEl *ui.ListElement[int, int]
		p := testLayoutPalette(false)
		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			wrap := ui.Box().Key("tall-wheel-wrap").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
			wrap.Children(func() {
				listEl = ui.List(
					func() []int { return rows },
					func(id int) int { return id },
					func(id int, _ ui.ListRow) {
						// 上方未测量历史行为 400px 巨型代码块，底端已测量行为 48px 短消息。
						h := float32(48)
						if id >= 18 && id <= 32 {
							h = 400
						}
						ui.Box().Key(fmt.Sprintf("tall-row-%d", id)).Style(
							s.Width(s.Fill), s.Height(h),
						).Label(fmt.Sprintf("TROW-%02d", id))
					},
				).Overscan(2).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
				listEl.TrackScroll(st).Scrollbars(false)
				AttachNativeListPhysics("tall-wheel", wrap, listEl.Element, st, NativeScrollOptions{
					OnScrollEvent: func(ev ui.ScrollEvent) {
						if ev.DY < 0 && listEl != nil {
							listEl.HoldPlace()
						}
					},
				})
			})
		}, 420, 320)
		defer tt.Close()
		if reduced {
			tt.SetReduceMotion(true)
		}
		tt.Frame()
		tt.Frame()

		anchorBefore, ok := tt.Find("TROW-37")
		if !ok {
			t.Fatal("未找到底部参考行 TROW-37")
		}
		// 连续发出两齿向上滚轮（共 -160px），覆盖跨未测量 400px 行与同向双齿累加。
		tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -80, false, 0)
		tt.Wheel(ui.Point{X: 200, Y: 160}, 0, -80, false, 0)
		if reduced {
			tt.Frame()
		} else {
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
		}
		anchorAfter, ok := tt.Find("TROW-37")
		if !ok {
			t.Fatalf("reduced=%v 向上滚 160px 后 TROW-37 不应因估算总高过冲飞出视口", reduced)
		}
		moved := anchorAfter.Y - anchorBefore.Y
		if abs32(moved-160) > 8 {
			t.Fatalf("reduced=%v 跨 400px 未测量行连滚两齿 -80px 应精确平移约 160px，实际 moved=%.1f（beforeY=%.1f afterY=%.1f）",
				reduced, moved, anchorBefore.Y, anchorAfter.Y)
		}
		assertCleanReactive(t, tt)
	}

	t.Run("normal_motion", func(t *testing.T) { runCase(t, false) })
	t.Run("reduced_motion", func(t *testing.T) { runCase(t, true) })
}
