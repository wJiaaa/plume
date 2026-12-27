package anim

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func TestStreamPaceMonotonicAndArrivalWindow(t *testing.T) {
	t0 := time.Now()
	var pace *StreamPace
	n1, _ := AdvanceReplyPrefixFor(&pace, "hello world", false, t0, false, "word", 0)
	n2, _ := AdvanceReplyPrefixFor(&pace, "hello world!", false, t0.Add(50*time.Millisecond), false, "word", 0)
	if n2 < n1 {
		t.Fatalf("AdvanceReplyPrefixFor 不可倒退：%d -> %d", n1, n2)
	}
	arr := AppendTextArrival(nil, t0, 10)
	arr = AppendTextArrival(arr, t0.Add(10*time.Second), 20)
	if len(arr) != 1 || arr[0].chars != 20 {
		t.Fatalf("过期流式到达记录应被裁剪：got=%+v", arr)
	}
}

func TestAnimRetainedComponentsCleanSignals(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(false)
	keySig := ui.NewSignal("first")
	textSig := ui.NewSignal("Streaming phrase for glide and swap")
	arrSig := ui.NewSignalFunc([]TextArrival{{at: time.Unix(1_000_000, 0), chars: 12}}, nil)
	var held ui.Reader[string]
	var fresh *freshMountTracker
	var wasFreshOnMount bool

	tt := ui.NewTester(func() {
		fresh = newFreshMountTracker()
		wasFreshOnMount = fresh.IsFresh()
		arrive := NewUserBubbleArriveTracker()
		held = PlumeHeldKey(keySig, 650*time.Millisecond, false)
		ui.Column().Style(s.Width(320), s.Gap(4)).Children(func() {
			row := ui.Row().Style(s.Gap(6), s.Align(s.Center))
			ApplyUserBubbleArrive(arrive, row, 1, time.Now(), false, false)
			row.Children(func() {
				DrawActionSpinner(14, p.Accent, false)
				DrawStatusSpinner(14, p.InkMuted, false)
				DrawPlumeBreathe(12, p.Accent, p.Violet, false)
				DrawThinkingOrbForMood(16, "breathing", false)
				DrawStreamTrace(arrSig, p.Accent, false)
				RotatingChevron(openSig, 12, p.Ink, 0, false)
				ToolChevron("tool-chev", openSig, openSig, p.InkMuted, false)
				RotatingChevronReveal(openSig, openSig, 12, p.Ink, false)
				RotatingDropdownChevron(openSig, 12, p.Ink, false)
			})
			primitive.Text(primitive.TextSpec{
				Value:         textSig.Get,
				FontSize:      13,
				Color:         func() s.Color { return p.InkFaint },
				GlideLitColor: func() s.Color { return p.Ink },
				TabularNums:   true,
				SingleLine:    true,
				Glide:         func() bool { return true },
			})
			PlumeScrollText("scroll-txt", textSig, 13, s.Regular, p.Ink, openSig, false)
			PlumeScrollText("scroll-static", "Static marquee string without reactive source", 13, s.Regular, p.Ink, openSig, false)
			PlumeSwapText("swap-txt", keySig, textSig, 13, p.InkFaint, p.Ink, false, false)
			PlumeReadout("readout-1", openSig, true, PlumeReadoutSeparator(), false, func() {
				ui.Text("42 tokens")
			})
		})
	}, 400, 300)

	if !wasFreshOnMount {
		t.Fatalf("挂载体内 FreshMountTracker 应为 true")
	}
	tt.Advance(32 * time.Millisecond)
	if fresh.IsFresh() {
		t.Fatalf("首帧过后 FreshMountTracker 应切换为 false")
	}
	openSig.Set(true)
	keySig.Set("second")
	textSig.Set("Updated long streaming phrase for testing marquee and swap width")
	tt.Advance(200 * time.Millisecond)
	if got := held.Peek(); got != "first" {
		t.Fatalf("未满 hold 窗口前 PlumeHeldKey 应保持旧值，got=%q", got)
	}
	tt.Advance(600 * time.Millisecond)
	if got := held.Peek(); got != "second" {
		t.Fatalf("超过 hold 窗口后 PlumeHeldKey 应切换到新值，got=%q", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestScrollTextClearResetsImmediatelyOnHoverExit(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	revealSig := ui.NewSignal(false)
	longTitle := "虚构主题可研报告撰写完整版验证退悬停当帧恢复宽度"

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(180), s.Height(32), s.Align(s.Center), s.Background(p.Shell)).Children(func() {
			PlumeScrollTextWithClear("ui10-exit-reset", longTitle, 14, s.Regular, p.Ink, revealSig, revealSig, 78, false)
		})
	}, 200, 40)
	tt.Frame()

	countInk := func(x0, x1 int) int {
		img := tt.Image()
		bgR, bgG, bgB, _ := img.At(195, 2).RGBA()
		n := 0
		for y := 8; y < 26; y++ {
			for x := x0; x < x1; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				dr := int(r>>8) - int(bgR>>8)
				dg := int(g>>8) - int(bgG>>8)
				db := int(b>>8) - int(bgB>>8)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				if dr+dg+db > 60 {
					n++
				}
			}
		}
		return n
	}

	// 1. 悬停进入并推进动画完毕：右侧清空区 [110..165] 应已清空让位给悬停按钮
	revealSig.Set(true)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if ink := countInk(112, 165); ink != 0 {
		t.Fatalf("悬停让位态右侧清空区应无残字，got=%d", ink)
	}

	// 2. 退出悬停当帧（0ms 延迟）：右侧 [112..148] 必须立即恢复完整标题文字，严禁出现空洞滞后
	revealSig.Set(false)
	tt.Frame()
	if ink := countInk(112, 148); ink < 20 {
		t.Fatalf("UI-10 退出悬停当帧右侧标题必须立即恢复完整宽度，实测仅检测到 %d 个墨迹像素", ink)
	}
}

func TestApplyReplyEntranceLifecycleAndDedupe(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = false
	tracker := NewReplyEntranceTracker()

	// 1. 首帧不可见（裸前缀暂缓）时提前卸载应释放标记，留待下次挂载补播。
	mounted := ui.NewSignal(true)
	visible := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Show(mounted.Get, func() {
			box := ui.Box().Style(s.Width(160), s.Height(30))
			ApplyReplyEntrance(box, ReplyEntranceSpec{
				Tracker:    tracker,
				MsgID:      42,
				HasVisible: visible.Get,
				Reduced:    func() bool { return false },
			})
			box.Children(func() { ui.Text("hello") })
		})
	}, 200, 60)
	tt.Frame()
	mounted.Set(false)
	tt.Frame()
	if tracker.items[42] {
		t.Fatalf("未起播前提前卸载应释放去重标记，避免后续错过首帧入场")
	}

	// 2. 再次挂载并变为可见后起播并完成收敛，卸载后保留标记防虚拟列表重挂重播。
	mounted.Set(true)
	tt.Frame()
	visible.Set(true)
	tt.Frame()
	for range 30 {
		tt.Advance(40 * time.Millisecond)
	}
	mounted.Set(false)
	tt.Frame()
	if !tracker.items[42] {
		t.Fatalf("已播放完成的助手消息应保留去重标记，防止虚拟列表重挂重播")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("ApplyReplyEntrance 存在信号异常：untracked=%v staticEffects=%v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestCountPillRollAndBounceOnCountChange(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	countSig := ui.NewSignal(2)
	palSig := ui.NewSignal(p)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(120), s.Height(48), s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			CountPill(CountPillSpec{
				Key:   "test-count-pill",
				Pal:   palSig,
				PadV:  2,
				PadH:  8,
				BgOf:  func(cur theme.Palette) s.Color { return cur.CardHover },
				FgCol: func() s.Color { return palSig.Get().Ink },
				Count: countSig.Get,
			})
		})
	}, 120, 48)
	defer tt.Close()
	tt.Frame()
	if !tt.HasExactText("2") {
		t.Fatalf("初始计数应为 2，got=%q", tt.Texts())
	}

	// 递增触发向上滚入与 pop 放大，期间像素变化且在 260ms 后稳定停帧。
	countSig.Set(3)
	tt.Advance(60 * time.Millisecond)
	midInc := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(240 * time.Millisecond)
	settledInc := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(midInc, settledInc) {
		t.Fatal("计数递增期间应呈现滚入与弹缩过渡")
	}
	if !tt.HasExactText("3") {
		t.Fatalf("递增后计数应更新为 3，got=%q", tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if !bytes.Equal(settledInc, tt.Image().Pix) {
		t.Fatal("计数徽章动画结束后应停帧保持像素静止")
	}

	// 递减触发向下滚入与 dip 轻缩，并平稳收敛回 2。
	countSig.Set(2)
	tt.Advance(60 * time.Millisecond)
	midDec := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(240 * time.Millisecond)
	settledDec := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(midDec, settledDec) {
		t.Fatal("计数递减期间应呈现反向滚入与轻缩过渡")
	}
	if !tt.HasExactText("2") {
		t.Fatalf("递减后计数应更新为 2，got=%q", tt.Texts())
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("CountPill 存在响应诊断异常: untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestAnimateStepArrivalAndTileStagger(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(240), s.Height(120), s.Background(p.Shell), s.Padding(12), s.Gap(8)).Children(func() {
			step := ui.Box().Style(s.Width(180), s.Height(24), s.Background(p.Card))
			AnimateStepArrival(step, PlumeDurationSlow, EasePlumeOut, false)
			step.Children(func() { ui.Text("读取 motion.go") })

			tile := ui.Box().Style(s.Width(80), s.Height(24), s.Background(p.Card))
			AnimateTileStaggerEnter(tile, 2, false)
			tile.Children(func() { ui.Text("att.png") })
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()
	early := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(380 * time.Millisecond)
	settled := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(early, settled) {
		t.Fatal("步骤落定入场与错峰附件在动画完成后像素应明显变化")
	}
	tt.Advance(200 * time.Millisecond)
	if !bytes.Equal(settled, tt.Image().Pix) {
		t.Fatal("入场动画收敛后应停帧保持静止")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("入场动效存在响应诊断异常: untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}
