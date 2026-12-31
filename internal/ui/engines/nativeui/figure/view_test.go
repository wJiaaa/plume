// view_test.go 校验播放、停止、时间轴与拖动：打开时静止，播完停钟，拖动写回变量。
package figure

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type figureHarness struct {
	*ui.Tester
	stoppedAt float64
	dragged   map[string]float64
	finished  bool
}

func mountFigure(t *testing.T, prog *Program, interactive bool) *figureHarness {
	t.Helper()
	h := &figureHarness{stoppedAt: -1}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	h.Tester = ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			View(Spec{
				Key: "fig", Program: func() *Program { return prog }, Label: func() string { return "示意图" },
				Labels:      Labels{Play: "播放", Pause: "暂停", Replay: "重播", Timeline: "时间"},
				Interactive: func() bool { return interactive },
				OnTime:      func(v float64) { h.stoppedAt = v },
				OnDrag:      func(values map[string]float64, done bool) { h.dragged, h.finished = values, done },
			})
		})
	}, 400, 320)
	t.Cleanup(h.Close)
	h.Frame()
	return h
}

func movingBall(duration float64) *Program {
	return &Program{Duration: duration, Scene: func(at float64) Scene {
		return Scene{X: Range{Min: 0, Max: 10, Set: true}, Y: Range{Min: 0, Max: 4, Set: true},
			Shapes: []Shape{{Kind: KindBody, Body: BodyBall, Points: []Vec{{1 + 2*at, 2}}, W: 1, H: 1, Color: "blue"}}}
	}}
}

func TestPlaybackStartsOnClickAndStopsAtEnd(t *testing.T) {
	h := mountFigure(t, movingBall(1), true)
	if h.FrameRequested() {
		t.Fatal("打开后应是静止的首帧，不应自动播放")
	}
	if !h.HasText("0.0 s") {
		t.Fatalf("应显示起始时间，texts=%q", h.Texts())
	}
	still := h.Image()
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	h.Advance(500 * time.Millisecond)
	h.Frame()
	if h.HasText("0.0 s") || string(still.Pix) == string(h.Image().Pix) {
		t.Fatal("播放后时间与画面都应变化")
	}
	h.Advance(900 * time.Millisecond)
	h.Frame()
	if !h.HasText("1.0 s") || h.stoppedAt != 1 {
		t.Fatalf("播完应停在末帧并回报时刻：texts=%q stoppedAt=%v", h.Texts(), h.stoppedAt)
	}
	h.Advance(300 * time.Millisecond)
	h.Frame()
	if h.FrameRequested() {
		t.Fatal("播完后不应继续请求新帧")
	}
	if err := h.Click("重播"); err != nil {
		t.Fatalf("末帧应提供重播：%v", err)
	}
}

func TestPauseKeepsCurrentMoment(t *testing.T) {
	h := mountFigure(t, movingBall(2), true)
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	h.Advance(600 * time.Millisecond)
	h.Frame()
	if err := h.Click("暂停"); err != nil {
		t.Fatal(err)
	}
	if h.stoppedAt <= 0 || h.stoppedAt >= 2 {
		t.Fatalf("暂停应停在中途：%v", h.stoppedAt)
	}
	h.Advance(300 * time.Millisecond)
	h.Frame()
	if h.FrameRequested() {
		t.Fatal("暂停后不应继续请求新帧")
	}
}

func TestLoopingFigureSlowsDownAndRests(t *testing.T) {
	prog := movingBall(2)
	prog.Loop = true
	h := mountFigure(t, prog, true)
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	if n := framesWithin(h.Tester, 3*time.Second); n < 60 || n > 100 {
		t.Fatalf("循环画面每秒最多 30 帧就够，3 秒画了 %d 帧", n)
	}
	h.Advance(25 * time.Second)
	still := h.Image()
	if n := framesWithin(h.Tester, 2*time.Second); n != 0 || string(still.Pix) != string(h.Image().Pix) {
		t.Fatalf("没人理以后应停住，2 秒里又画了 %d 帧", n)
	}

	h.MoveTo(ui.Point{X: 200, Y: 60})
	if n := framesWithin(h.Tester, time.Second); n < 20 || string(still.Pix) == string(h.Image().Pix) {
		t.Fatalf("指针移上来应接着播，1 秒只画了 %d 帧", n)
	}
	if err := h.Click("暂停"); err != nil {
		t.Fatalf("停住过以后仍应能暂停：%v", err)
	}
	paused := h.stoppedAt
	h.MoveTo(ui.Point{X: 220, Y: 70})
	h.Advance(time.Second)
	if h.stoppedAt != paused {
		t.Fatalf("用户按了暂停，指针移上来不应自己播：从 %v 到了 %v", paused, h.stoppedAt)
	}
}

func TestRestingFigureResumesUnderAMovingPointer(t *testing.T) {
	prog := movingBall(2)
	prog.Loop = true
	h := mountFigure(t, prog, true)
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	h.Advance(25 * time.Second)
	at := h.stoppedAt
	// 指针连着移动，每次间隔比一帧还短，也要能接着播。
	for i := range 40 {
		h.MoveTo(ui.Point{X: 100 + float32(i), Y: 60})
		h.Advance(8 * time.Millisecond)
	}
	if h.stoppedAt == at {
		t.Fatal("指针一直在动时应接着播")
	}
}

func TestOneShotFigurePlaysToTheEndWithoutResting(t *testing.T) {
	h := mountFigure(t, movingBall(30), true)
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	h.Advance(31 * time.Second)
	if h.stoppedAt != 30 {
		t.Fatalf("只放一遍的画面应放完，停在 %v", h.stoppedAt)
	}
}

func TestStillFigureHasNoTimeline(t *testing.T) {
	if h := mountFigure(t, movingBall(0), true); h.HasText("0.0 s") {
		t.Fatal("没有动画的图不应出现时间轴")
	}
}

func circleHandle() *Program {
	return &Program{Scene: func(float64) Scene {
		return Scene{X: Range{Min: -1, Max: 1, Set: true}, Y: Range{Min: -1, Max: 1, Set: true}, Equal: true,
			Shapes: []Shape{{Kind: KindPoint, Points: []Vec{{0.5, 0}}, Drag: Drag{Angle: "a"}}}}
	}}
}

func TestDraggingPointWritesVariable(t *testing.T) {
	h := mountFigure(t, circleHandle(), true)
	var handle, top ui.Point
	m := NewMapper(Range{Min: -1, Max: 1}, Range{Min: -1, Max: 1}, canvasPad, canvasPad, 400-2*canvasPad, DefaultHeight-2*canvasPad, true)
	handle.X, handle.Y = m.At(Vec{0.5, 0})
	top.X, top.Y = m.At(Vec{0, 0.8})

	h.Drag(handle, top)
	if h.dragged == nil || math.Abs(h.dragged["a"]-90) > 3 || !h.finished {
		t.Fatalf("拖到正上方应写回约 90 度：%v done=%v", h.dragged, h.finished)
	}
	h.dragged = nil
	h.Drag(ui.Point{X: 20, Y: 20}, top)
	if h.dragged != nil {
		t.Fatalf("没按在点上不应写回变量：%v", h.dragged)
	}
	if err := h.Focus("示意图"); err != nil {
		t.Fatal(err)
	}
	h.Key(0, ui.KeyUp)
	if math.Abs(h.dragged["a"]-keyAngleStep) > 0.01 {
		t.Fatalf("方向键应按固定步长转动：%v", h.dragged)
	}
}

func TestReadOnlyFigureIgnoresInput(t *testing.T) {
	h := mountFigure(t, circleHandle(), false)
	m := NewMapper(Range{Min: -1, Max: 1}, Range{Min: -1, Max: 1}, canvasPad, canvasPad, 400-2*canvasPad, DefaultHeight-2*canvasPad, true)
	x, y := m.At(Vec{0.5, 0})
	h.Drag(ui.Point{X: x, Y: y}, ui.Point{X: x, Y: y - 60})
	if h.dragged != nil {
		t.Fatalf("只读时不应写回变量：%v", h.dragged)
	}
}

func imageBounds(t *testing.T, h *ui.Tester, name string) ui.Rect {
	t.Helper()
	for _, info := range h.AccessAll() {
		if info.Role == ui.RoleImage && info.Name == name {
			return info.Bounds
		}
	}
	t.Fatalf("没有找到图 %q", name)
	return ui.Rect{}
}

func mountRow(t *testing.T, width float32, specs ...Spec) *ui.Tester {
	t.Helper()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	h := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(16)).Children(func() {
			for _, spec := range specs {
				View(spec)
			}
		})
	}, width, 700)
	t.Cleanup(h.Close)
	h.Frame()
	return h
}

func wideScene(equal bool) func() *Program {
	prog := &Program{Scene: func(float64) Scene {
		return Scene{X: Range{Min: -5, Max: 5, Set: true}, Y: Range{Min: 0, Max: 3, Set: true}, Equal: equal,
			Shapes: []Shape{{Kind: KindBody, Body: BodyBall, Points: []Vec{{0, 1}}, W: 1, H: 1}}}
	}}
	return func() *Program { return prog }
}

func TestCanvasHeightFollowsWidthWhenProportional(t *testing.T) {
	label := func() string { return "图" }
	for _, tc := range []struct {
		name     string
		width    float32
		equal    bool
		min, max float32
	}{
		{"宽处用声明的高度", 760, true, 240, 240},
		{"对话窄时跟着收", 545, true, 160, 200},
		{"侧栏里不留大片空白", 344, true, MinHeight, 130},
		{"两轴不等比时不变", 344, false, 240, 240},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := imageBounds(t, mountRow(t, tc.width, Spec{Key: "wide", Program: wideScene(tc.equal), Label: label}), "图")
			if b.W < tc.width-1 || b.H < tc.min || b.H > tc.max {
				t.Fatalf("宽 %v 时画布应高 %v–%v，实际 %+v", tc.width, tc.min, tc.max, b)
			}
		})
	}
}

func TestFixedWidthFigureCentersOnItsOwnLine(t *testing.T) {
	specs := []Spec{
		{Key: "a", Program: wideScene(true), Width: 240, InRow: true, Label: func() string { return "圆" }},
		{Key: "b", Program: wideScene(false), InRow: true, Label: func() string { return "曲线" }},
	}
	narrow := mountRow(t, 344, specs...)
	if b := imageBounds(t, narrow, "圆"); math.Abs(float64(b.X-(344-240)/2)) > 1 {
		t.Fatalf("独占一行时应居中：%+v", b)
	}
	wide := mountRow(t, 760, specs...)
	if a, b := imageBounds(t, wide, "圆"), imageBounds(t, wide, "曲线"); a.X != 0 || b.X != 256 || b.W < 503 {
		t.Fatalf("并排时应从左排满：%+v %+v", a, b)
	}
}

func TestNeighbouringBodyNamesMoveApart(t *testing.T) {
	label := func(x, y float32) queuedLabel {
		return queuedLabel{lay: labelLayout{w: 50, h: 16}, body: true, spots: [][2]float32{{x, y}}}
	}
	c := &canvas{labels: []queuedLabel{label(130, 20), label(100, 20), label(110, 80)}}
	c.spreadBodyLabels()
	right, left, below := c.labels[0].spots[0], c.labels[1].spots[0], c.labels[2].spots[0]
	if right[0]-left[0]-50 < labelGap || left[0] != 100-(right[0]-130) {
		t.Fatalf("相邻名称应向两侧等量让开：左 %v 右 %v", left, right)
	}
	if below[0] != 110 {
		t.Fatalf("不在同一高度的名称不应移动：%v", below)
	}
}

func TestFigureLabelsWithDefaultsAndPlaybackLifecycleGuards(t *testing.T) {
	// 1. Labels{}.WithDefaults() 提供非空中性英文文案。
	def := (Labels{}).WithDefaults()
	for name, val := range map[string]string{
		"Play":     def.Play,
		"Pause":    def.Pause,
		"Replay":   def.Replay,
		"Timeline": def.Timeline,
	} {
		if val == "" {
			t.Fatalf("Labels.WithDefaults().%s must not be empty", name)
		}
		for _, r := range val {
			if r >= 0x3000 && r <= 0x9FFF || r >= 0xFF00 && r <= 0xFFEF {
				t.Fatalf("Labels.WithDefaults().%s must stay neutral English, got %q", name, val)
			}
		}
	}

	// 2. 播放中卸载（OnCleanup）应停钟并清理，无 OwnedWrites 或 panic；
	//    播放中 Program 切换为 Duration <= 0 时帧回调首行守卫须安全停播。
	show := ui.NewSignal(true)
	progSig := ui.NewSignal(movingBall(2))
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Show(show.Get, func() {
			View(Spec{
				Key:         "fig-life",
				Program:     progSig.Get,
				Label:       func() string { return "生命周期图" },
				Interactive: func() bool { return true },
			})
		})
	}, 400, 320)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Play"); err != nil {
		t.Fatalf("未注入 Labels 时应使用默认 Play 按钮：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 切换为 Duration=0 后下一帧不应触发除零 NaN 或持续请求帧。
	progSig.Set(movingBall(0))
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("Program Duration<=0 后帧回调应立即停播")
	}

	// 重新切换回可播放图并卸载组件，应通过 OnCleanup 停播且无 OwnedWrites。
	progSig.Set(movingBall(2))
	tt.Frame()
	if err := tt.Click("Play"); err != nil {
		t.Fatalf("重新播放失败：%v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	show.Set(false)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("组件卸载后 OnCleanup 应调用 st.stop() 停止帧循环")
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", ow)
	}
}
