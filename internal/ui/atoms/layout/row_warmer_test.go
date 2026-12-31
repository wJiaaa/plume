// row_warmer_test.go 验证空闲时逐行预搭视口外内容：不影响正在看的画面、不点亮滚动条，之后滚动不必临时搭建。
package layout

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type warmHarness struct {
	*ui.Tester
	list  *ui.ListElement[int, int]
	st    *ui.ScrollState
	idle  *ui.Signal[bool]
	built map[int]int
	bg    s.Color
}

func mountWarmList(t *testing.T, rows int, hold func(int) bool) *warmHarness {
	t.Helper()
	h := &warmHarness{st: ui.NewScrollState(), built: map[int]int{}}
	items := make([]int, rows)
	for i := range items {
		items[i] = i
	}
	h.Tester = ui.NewTester(func() {
		h.idle = ui.NewSignal(true)
		pal := testLayoutPalette(false)
		h.bg = pal.Shell
		theme.Bind(theme.StaticReader(pal))
		wrap := ui.Box().Key("warm-wrap").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(pal.Shell))
		wrap.Children(func() {
			h.list = ui.List(func() []int { return items }, func(i int) int { return i }, func(i int, _ ui.ListRow) {
				h.built[i]++
				// 越早的行越高：估算高度与真实高度差得远，量准后总高会明显变化。
				ui.Box().Style(s.Width(200), s.Height(float32(40+(rows-i)*3))).Label(fmt.Sprintf("ROW-%d", i))
			}).Overscan(2).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
			h.list.TrackScroll(h.st).Scrollbars(false)
			NewRowWarmer(RowWarmerSpec[int, int]{
				List: h.list, Scroll: h.st, Items: func() []int { return items }, Key: func(i int) int { return i }, Hold: hold,
				Idle: func() bool { return h.idle.Get() },
			})
			AttachNativeListPhysics("warm", wrap, h.list.Element, h.st, NativeScrollOptions{})
		})
	}, 420, 320)
	for range 4 {
		h.Frame()
	}
	return h
}

// barShown 报告右缘是否画出了滚动条。
func (h *warmHarness) barShown() bool {
	img := h.Image()
	b := img.Bounds()
	want := img.RGBAAt(b.Dx()/2+b.Dx()/4, b.Dy()/2)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if img.RGBAAt(b.Max.X-b.Dx()/100, y) != want {
			return true
		}
	}
	return false
}

func always(int) bool { return true }

func TestIdleListPreparesRowsWithoutTouchingTheView(t *testing.T) {
	h := mountWarmList(t, 80, always)
	for range 80 { // 等首次定位点亮的滚动条淡出，期间保持忙碌，不开始预搭
		h.idle.Set(false)
		h.Advance(16 * time.Millisecond)
	}
	before := len(h.built)
	if h.barShown() {
		t.Fatal("静置后滚动条应已淡出")
	}
	anchor, ok := h.Find("ROW-79")
	if !ok {
		t.Fatal("未找到末行")
	}
	h.idle.Set(true)
	for f := range 200 {
		was := len(h.built)
		h.Advance(16 * time.Millisecond)
		if got := len(h.built) - was; got > 1 {
			t.Fatalf("第 %d 帧一次搭了 %d 行，应逐行搭建", f, got)
		}
		if now, ok := h.Find("ROW-79"); !ok || abs32(now.Y-anchor.Y) > 0.5 {
			t.Fatalf("第 %d 帧预搭让画面移动了：%.1f → %.1f", f, anchor.Y, now.Y)
		}
		if f%10 == 0 && h.barShown() {
			t.Fatalf("第 %d 帧没有人滚动，滚动条却亮了", f)
		}
	}
	if len(h.built)-before < 40 {
		t.Fatalf("空闲三秒只预搭了 %d 行", len(h.built)-before)
	}

	rows := len(h.built)
	at := ui.Point{X: 200, Y: 160}
	shown := false
	for range 30 {
		h.Scroll(at, 0, -60)
		h.Advance(16 * time.Millisecond)
		shown = shown || h.barShown()
	}
	if len(h.built) != rows {
		t.Fatalf("向上滚过已预搭的行又临时搭了 %d 行", len(h.built)-rows)
	}
	for i, n := range h.built {
		if n > 1 {
			t.Fatalf("第 %d 行被重复搭了 %d 次", i, n)
		}
	}
	if !shown {
		t.Fatal("用户滚动时滚动条应亮起")
	}
}

func TestBusyListPreparesNothing(t *testing.T) {
	h := mountWarmList(t, 60, always)
	h.idle.Set(false)
	h.Frame()
	before := len(h.built)
	for range 120 {
		h.Advance(16 * time.Millisecond)
	}
	if len(h.built) != before {
		t.Fatalf("输出或拖动期间不应预搭，却多搭了 %d 行", len(h.built)-before)
	}
}

func TestRowsNotHeldAreOnlyMeasured(t *testing.T) {
	h := mountWarmList(t, 60, func(i int) bool { return i%2 == 0 })
	for range 200 {
		h.Advance(16 * time.Millisecond)
	}
	if _, ok := h.Find("ROW-40"); !ok {
		t.Fatal("允许保留的行应仍在")
	}
	if _, ok := h.Find("ROW-41"); ok {
		t.Fatal("不保留的行量完高度就应卸下")
	}
}

func TestUserScrollingPausesPreparation(t *testing.T) {
	h := mountWarmList(t, 120, always)
	at := ui.Point{X: 200, Y: 160}
	near := func() int { // 视口上方第三行起，只可能是预搭出来的
		first, _ := h.list.Visible()
		n := 0
		for i := range h.built {
			if i < first-rowWarmBeside {
				n++
			}
		}
		return n
	}
	for f := range 60 { // 连续滚动近一秒，远超停下后的等待时间
		h.Scroll(at, 0, -12)
		h.Advance(16 * time.Millisecond)
		if n := near(); n > 0 {
			t.Fatalf("第 %d 帧还在滚动就预搭了 %d 行", f, n)
		}
	}
	for range 60 {
		h.Advance(16 * time.Millisecond)
	}
	if n := near(); n < 10 {
		t.Fatalf("停下近一秒应已继续预搭，实际 %d 行", n)
	}
}

func TestScrollRestartsPreparationAfterPreviousRunCompletes(t *testing.T) {
	h := mountWarmList(t, 200, always)
	// 先停稳直到首轮预搭彻底结束（w.cancel == nil，覆盖视口上方 60 行）。
	for range 260 {
		h.Advance(16 * time.Millisecond)
	}
	afterFirstRun := len(h.built)
	if afterFirstRun < 60 {
		t.Fatalf("首轮静止预搭行数不足：%d", afterFirstRun)
	}
	if afterFirstRun >= 180 {
		t.Fatalf("首轮预搭不应覆盖远端全部行：%d", afterFirstRun)
	}

	// 滚动到尚未预搭的更靠前区域，停稳后应重新调度并继续预搭新视口附近的行。
	at := ui.Point{X: 200, Y: 160}
	for range 40 {
		h.Scroll(at, 0, -240)
		h.Advance(16 * time.Millisecond)
	}
	afterScroll := len(h.built)
	for range 200 {
		h.Advance(16 * time.Millisecond)
	}
	if len(h.built) <= afterScroll {
		t.Fatalf("上一轮预搭结束后滚动并停稳应重启预搭：scroll=%d final=%d", afterScroll, len(h.built))
	}
}

func TestRowWarmerLimitsOffscreenHeldRowsWhileMeasuringReach(t *testing.T) {
	h := mountWarmList(t, 120, always)
	for range 260 {
		h.Advance(16 * time.Millisecond)
	}
	first, _ := h.list.Visible()
	near := first - 10
	far := first - rowHoldReach - 10
	if near < 0 || far < 0 {
		t.Fatalf("可见起始行异常：first=%d", first)
	}
	if _, ok := h.Find(fmt.Sprintf("ROW-%d", near)); !ok {
		t.Fatalf("常驻窗口内的行 ROW-%d 应保持挂载", near)
	}
	if h.built[far] != 1 {
		t.Fatalf("测高窗口内的远行 ROW-%d 应完成一次预量高度：built=%d", far, h.built[far])
	}
	if _, ok := h.Find(fmt.Sprintf("ROW-%d", far)); ok {
		t.Fatalf("超出常驻窗口的远行 ROW-%d 量完高度后应及时卸载", far)
	}
	if u := h.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", u)
	}
	if st := h.StaticEffects(); len(st) > 0 {
		t.Fatalf("存在静态无依赖 Effect/Watch：%v", st)
	}
}

func TestRowWarmerReleasesOffscreenRowsWhenWindowHidden(t *testing.T) {
	h := mountWarmList(t, 80, always)
	for range 160 {
		h.Advance(16 * time.Millisecond)
	}
	first, _ := h.list.Visible()
	near := first - 10
	if _, ok := h.Find(fmt.Sprintf("ROW-%d", near)); !ok {
		t.Fatalf("隐藏前常驻离屏行 ROW-%d 应已挂载", near)
	}

	h.SetWindowHidden(true)
	h.Frame()
	h.Advance(16 * time.Millisecond)
	if _, ok := h.Find(fmt.Sprintf("ROW-%d", near)); ok {
		t.Fatalf("窗口隐藏后应释放离屏常驻行 ROW-%d", near)
	}
	builtWhileHidden := len(h.built)
	for range 60 {
		h.Advance(16 * time.Millisecond)
	}
	if len(h.built) != builtWhileHidden {
		t.Fatalf("窗口隐藏期间不应继续预搭离屏行：before=%d after=%d", builtWhileHidden, len(h.built))
	}

	h.SetWindowHidden(false)
	for range 120 {
		h.Advance(16 * time.Millisecond)
	}
	if _, ok := h.Find(fmt.Sprintf("ROW-%d", near)); !ok {
		t.Fatalf("窗口恢复显示后应重新预搭附近离屏行 ROW-%d", near)
	}
	if u := h.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", u)
	}
	if st := h.StaticEffects(); len(st) > 0 {
		t.Fatalf("存在静态无依赖 Effect/Watch：%v", st)
	}
}

func TestResizeScrollAnchorRecomputesShrinkingTallRowHeight(t *testing.T) {
	widthSig := ui.NewSignal(float32(160))
	var rowEl ui.Element
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(func() s.Length { return s.Px(widthSig.Get()) })).Children(func() {
			rowEl = ui.Box().Style(s.Width(s.Fill)).Children(func() {
				ui.Text("a very long paragraph that wraps into many lines when the container is narrow and collapses shorter when widened").Style(s.FontSize(14))
			})
		})
	}, 600, 300)
	defer tt.Close()
	tt.Frame()

	narrowH := rowEl.Bounds().H
	if narrowH < 50 {
		t.Fatalf("窄宽度下文本行应折成多行，narrowH=%v", narrowH)
	}

	anchor := NewResizeScrollAnchor()
	anchor.TrackRow(func() int { return 0 }, rowEl)
	anchor.OnWidth(160)
	anchor.heldEl = rowEl
	anchor.heldFixedY = narrowH - 5
	anchor.heldValid = true

	// 仅触发 OnWidth(560) 而不先提交新帧：旧 Bounds().H 仍是 narrowH，但新宽下实际高度已显著变矮。
	anchor.OnWidth(560)
	idx, off, ok := anchor.Resolve(
		func() ui.Rect { return ui.Rect{W: 560, H: 300} },
		func() (int, int) { return 0, 1 },
		func() float32 { return 100 },
		func() bool { return true },
	)
	if !ok || idx != 0 {
		t.Fatalf("宽变锁定期间应保持锚定行 0：ok=%v idx=%d", ok, idx)
	}
	_, wideH := rowEl.MeasureWithin(560, 1e9)
	if wideH >= narrowH-10 {
		t.Fatalf("变宽后测量高度应明显变矮：narrowH=%v wideH=%v", narrowH, wideH)
	}
	if off >= wideH {
		t.Fatalf("锁定偏移必须按新宽实测高度钳位，不得沿用旧 Bounds().H 越界：off=%v wideH=%v narrowH=%v", off, wideH, narrowH)
	}
}
