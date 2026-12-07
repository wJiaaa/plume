package anim

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestStreamPaceMonotonicAndArrivalWindow(t *testing.T) {
	t0 := time.Now()
	var pace *StreamPace
	n1, _ := AdvanceReplyPrefix(&pace, "hello world", false, t0, false)
	n2, _ := AdvanceReplyPrefix(&pace, "hello world!", false, t0.Add(50*time.Millisecond), false)
	if n2 < n1 {
		t.Fatalf("AdvanceReplyPrefix 不可倒退：%d -> %d", n1, n2)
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
	countSig := ui.NewSignal(float32(10))
	arrSig := ui.NewSignalFunc([]TextArrival{{at: time.Unix(1_000_000, 0), chars: 12}}, nil)
	var held ui.Reader[string]
	var counted ui.Reader[float32]
	var fresh *FreshMountTracker
	var wasFreshOnMount bool

	tt := ui.NewTester(func() {
		fresh = NewFreshMountTracker()
		wasFreshOnMount = fresh.IsFresh()
		arrive := NewUserBubbleArriveTracker()
		held = PlumeHeldKey(keySig, 650*time.Millisecond, false)
		counted = PlumeCountUp(countSig, 240*time.Millisecond, false, false)
		ui.Column().Style(s.Width(320), s.Gap(4)).Children(func() {
			row := ui.Row().Style(s.Gap(6), s.Align(s.Center))
			ApplyUserBubbleArrive(arrive, row, 1, time.Now(), false, false)
			row.Children(func() {
				DrawActionSpinner(14, p.Accent, false)
				DrawStatusSpinner(14, p.InkMuted, false)
				DrawPlumeBreathe(12, p.Accent, p.Violet, false)
				DrawThinkingOrbForMood(16, "breathing", p, false)
				DrawStreamTrace(arrSig, p.Accent, false)
				RotatingChevron(openSig, 12, p.Ink, 0, false)
				ToolChevron("tool-chev", openSig, openSig, p.InkMuted, false)
				RotatingChevronReveal(openSig, openSig, 12, p.Ink, false)
				RotatingDropdownChevron(openSig, 12, p.Ink, false)
			})
			PlumeGlideText(textSig, 13, p.InkFaint, p.Ink, false)
			PlumeScrollText("scroll-txt", textSig, 13, s.Regular, p.Ink, openSig, false)
			PlumeScrollText("scroll-static", "Static marquee string without reactive source", 13, s.Regular, p.Ink, openSig, false)
			PlumeSwapText("swap-txt", keySig, textSig, 13, p.InkFaint, p.Ink, false, false)
			PlumeReadout(p, "readout-1", openSig, true, PlumeReadoutSeparator(p), false, func() {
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
	countSig.Set(100)
	tt.Advance(200 * time.Millisecond)
	if got := held.Peek(); got != "first" {
		t.Fatalf("未满 hold 窗口前 PlumeHeldKey 应保持旧值，got=%q", got)
	}
	tt.Advance(600 * time.Millisecond)
	if got := held.Peek(); got != "second" {
		t.Fatalf("超过 hold 窗口后 PlumeHeldKey 应切换到新值，got=%q", got)
	}
	if got := counted.Peek(); got < 99 {
		t.Fatalf("超过动画时长后 PlumeCountUp 应收敛至 100，got=%.2f", got)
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
