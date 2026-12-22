package layout

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到未追踪的信号读 (Untracked): %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到静态无效副作用 (StaticEffects): %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到非法自写信号 (OwnedWrites): %v", got)
	}
}

func TestLayoutComponentsRenderAndInteract(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	toggled := false
	prefW := float32(260)
	widthSig := ui.NewSignal(prefW)
	activeSig := ui.NewSignal(false)
	var st EdgeResizerState
	scrollSt := ui.NewScrollState()

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("host").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			SplitPaneToggle("split-btn", "切换侧栏", "展开或收起", true, false, func() {
				toggled = true
			})
			EdgeResizer(&st, EdgeResizerSpec{
				Key:          "edge-resizer",
				Label:        "调整宽度",
				Enabled:      true,
				Width:        widthSig,
				Active:       activeSig,
				MinWidth:     200,
				MaxWidth:     400,
				DefaultWidth: 248,
				PrefWidth:    &prefW,
				LeftX:        func(w float32) float32 { return w },
			})
			ui.ScrollView().Key("dummy-sc").TrackScroll(scrollSt).Style(s.Width(100), s.Height(200)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(600))
			})
			VerticalScrollThumb("vthumb", scrollSt, float32(300), true)
			HorizontalEdgeFade("hfade", p.Shell, float32(16), float32(16))
		})
	}, 600, 400)
	tester.Frame()

	if err := tester.Click("切换侧栏"); err != nil {
		t.Fatalf("点击分栏开关按钮失败：%v", err)
	}
	if !toggled {
		t.Fatal("点击分栏开关按钮未触发 onClick")
	}

	// 验证 EdgeResizer 拖拽调整宽度与松手清态。
	tester.Press(ui.Point{X: 264, Y: 180}, 0)
	if !st.Dragging || !activeSig.Peek() {
		t.Fatalf("按下 EdgeResizer 后应进入拖拽态：st.Dragging=%v active=%v", st.Dragging, activeSig.Peek())
	}
	tester.MoveTo(ui.Point{X: 304, Y: 180})
	tester.Release(ui.Point{X: 304, Y: 180})
	if st.Dragging {
		t.Fatalf("松手后 EdgeResizer 应清除拖拽态：st.Dragging=%v", st.Dragging)
	}
	if !activeSig.Peek() {
		t.Fatal("松手时指针仍在分栏线热区上，Active 应保持悬停活跃")
	}
	tester.MoveTo(ui.Point{X: 10, Y: 10})
	if activeSig.Peek() {
		t.Fatal("移出热区后 EdgeResizer 的 Active 应恢复为 false")
	}
	if widthSig.Peek() != 300 || prefW != 300 {
		t.Fatalf("拖拽 +40px 后宽度应更新为 300：sig=%.1f prefW=%.1f", widthSig.Peek(), prefW)
	}

	if sb := ScrollbarStyle(p); sb.ThumbWidth != 4 || sb.TrackWidth != 8 {
		t.Fatalf("标准滚动条尺寸异常：%+v", sb)
	}
	if sb := SubtleScrollbarStyle(p, 0); sb.TrackWidth != 8 {
		t.Fatalf("轻滚动条默认轨道宽度异常：%+v", sb)
	}
	if g := EdgeFadeGradient(p.Shell, 180); len(g.Stops) != 8 {
		t.Fatalf("边缘渐隐梯度段数应为 8，实际 %d", len(g.Stops))
	}
	if g := EdgeFadeGradient(p.Shell, 90); g.Angle != 90 || len(g.Stops) != 8 {
		t.Fatalf("水平渐隐梯度异常：angle=%v stops=%d", g.Angle, len(g.Stops))
	}
	if g := EdgeFadeGradient(p.Shell, 270); g.Angle != 270 || len(g.Stops) != 8 {
		t.Fatalf("右侧水平渐隐梯度异常：angle=%v stops=%d", g.Angle, len(g.Stops))
	}
	assertCleanReactive(t, tester)
}

func TestLayoutSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	fadeCol := ui.NewSignal(s.Hex("#ffffff"))
	viewH := ui.NewSignal(float32(120))
	overscroll := ui.NewSignal(float32(0))
	hostHov := ui.NewSignal(false)
	edgeHov := ui.NewSignal(false)

	st1 := ui.NewScrollState()
	st2 := ui.NewScrollState()
	barSt := ui.NewScrollState()
	barNilSt := ui.NewScrollState()

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(320), s.Height(360), s.Gap(8)).Children(func() {
				// 1. NativeScrollOptions: EdgeFadeColor 动态 + nil 边界
				ui.Box().Style(s.Width(s.Fill), s.Height(100)).Children(func() {
					NativeScroll("ns-spec-dyn", st1, NativeScrollOptions{
						EdgeFadeColor: fadeCol.Get,
					}, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(300))
					})
				})
				ui.Box().Style(s.Width(s.Fill), s.Height(80)).Children(func() {
					NativeScroll("ns-spec-nil", st2, NativeScrollOptions{}, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(200))
					})
				})
				// 2. OverlayScrollbarSpec: 4 组动态 + nil 边界
				ui.Box().Style(s.Width(s.Fill), s.Height(120)).Children(func() {
					OverlayScrollbar(OverlayScrollbarSpec{
						Key:         "bar-spec-dyn",
						State:       barSt,
						ViewHeight:  viewH.Get,
						Overscroll:  overscroll.Get,
						HostHovered: hostHov.Get,
						EdgeHovered: edgeHov.Get,
						ShowOnHover: true,
					})
					OverlayScrollbar(OverlayScrollbarSpec{
						Key:   "bar-spec-nil",
						State: barNilSt,
					})
				})
			})
		})
	}, 360, 400)
	defer tt.Close()
	tt.Frame()

	// 热更新全部字段：渐变色、视口高度、越界、悬停状态与 0/false 边界
	fadeCol.Set(s.Hex("#111214"))
	viewH.Set(140)
	overscroll.Set(18)
	hostHov.Set(true)
	edgeHov.Set(true)
	tt.Frame()

	fadeCol.Set(s.Color{})
	viewH.Set(0)
	overscroll.Set(0)
	hostHov.Set(false)
	edgeHov.Set(false)
	tt.Frame()
	assertCleanReactive(t, tt)
}
