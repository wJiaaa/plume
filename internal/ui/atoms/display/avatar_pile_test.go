package display

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestOrderAvatarPileFocusAndOverflow(t *testing.T) {
	items := []AvatarPileItem{
		{ID: "a", Avatar: Avatar{Shape: "circle", Color: "blue"}, Mood: AvatarMoodWorking},
		{ID: "b", Avatar: Avatar{Shape: "drop", Color: "green"}, Mood: AvatarMoodWorking},
		{ID: "c", Avatar: Avatar{Shape: "squircle", Color: "pink"}, Mood: AvatarMoodDone},
		{ID: "d", Avatar: Avatar{Shape: "blob", Color: "teal"}, Mood: AvatarMoodWaiting},
		{ID: "e", Avatar: Avatar{Shape: "cloud", Color: "violet"}, Mood: AvatarMoodFailed},
	}

	// 未聚焦时保持原顺序，超过 max=3 预留 1 枚给 +N：返回 2 张脸 + overflow=3（总计 3 枚币）。
	shown, overflow := OrderAvatarPile(items, "", 3)
	if len(shown) != 2 || overflow != 3 {
		t.Fatalf("got len=%d overflow=%d, want 2 and 3", len(shown), overflow)
	}
	if shown[0].ID != "a" || shown[1].ID != "b" {
		t.Fatalf("unexpected order without focus: %+v", shown)
	}

	// 聚焦第 5 项 e 时应将 e 放到可见末尾（第 2 张脸，最顶层贴近标题），其余前 room-1 项保留在前面。
	shown, overflow = OrderAvatarPile(items, "e", 3)
	if len(shown) != 2 || overflow != 3 {
		t.Fatalf("got len=%d overflow=%d, want 2 and 3", len(shown), overflow)
	}
	if shown[0].ID != "a" || shown[1].ID != "e" {
		t.Fatalf("focus item should sit at visible tail, got %+v", shown)
	}

	// 数量未超限时焦点项也应挪到最后。
	shown, overflow = OrderAvatarPile(items[:3], "a", 3)
	if len(shown) != 3 || overflow != 0 {
		t.Fatalf("got len=%d overflow=%d, want 3 and 0", len(shown), overflow)
	}
	if shown[0].ID != "b" || shown[1].ID != "c" || shown[2].ID != "a" {
		t.Fatalf("focus item within cap should sit at tail, got %+v", shown)
	}
}

func TestAvatarPileRendersWithOverflowAndFanOut(t *testing.T) {
	items := []AvatarPileItem{
		{ID: "t1", Avatar: Avatar{Shape: "circle", Color: "blue"}, Mood: AvatarMoodWorking},
		{ID: "t2", Avatar: Avatar{Shape: "drop", Color: "green"}, Mood: AvatarMoodWaiting},
		{ID: "t3", Avatar: Avatar{Shape: "squircle", Color: "pink"}, Mood: AvatarMoodDone},
		{ID: "t4", Avatar: Avatar{Shape: "blob", Color: "teal"}, Mood: AvatarMoodFailed},
	}
	for _, dark := range []bool{false, true} {
		for _, expanded := range []bool{false, true} {
			p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
			p.Reduced = true
			tester := ui.NewTester(func() {
				c := ui.Current()
				theme.Bind(theme.StaticReader(p))
				c.Root().Style(s.Background(p.Shell))
				AvatarPile(AvatarPileOptions{
					Key:      "test-pile",
					Items:    items,
					FocusID:  "t4",
					Size:     26,
					Max:      3,
					Surface:  p.Card,
					Expanded: func() bool { return expanded },
				})
			}, 300, 80)
			tester.Frame()
			if !tester.HasText("+2") {
				t.Fatalf("dark=%v expanded=%v: expected +2 overflow coin (4 items, max=3 -> 2 faces + +2), texts=%v", dark, expanded, tester.Texts())
			}
			assertCleanReactive(t, tester)
		}
	}
}

func TestAgentAvatarAnimatedMoodTransitionsAndReduced(t *testing.T) {
	av := Avatar{Shape: "drop", Color: "green"}
	for _, reduced := range []bool{false, true} {
		mood := ui.NewSignal(AvatarMoodWorking)
		hovered := ui.NewSignal(false)
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		p.Reduced = reduced
		tester := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			AgentAvatarAnimated("anim-av", av, 22, mood, hovered)
		}, 120, 80)
		tester.Frame()
		hovered.Set(true)
		tester.Advance(50 * time.Millisecond)
		hovered.Set(false)
		mood.Set(AvatarMoodDone)
		tester.Advance(100 * time.Millisecond)
		mood.Set(AvatarMoodWorking)
		tester.Advance(50 * time.Millisecond)
		mood.Set(AvatarMoodWaiting)
		tester.Advance(50 * time.Millisecond)
		mood.Set(AvatarMoodFailed)
		tester.Advance(100 * time.Millisecond)
		mood.Set(AvatarMoodStopped)
		tester.Advance(400 * time.Millisecond)
		assertCleanReactive(t, tester)
	}
}

func TestAvatarPileFixedWidthNoJitterAndStoppedDesaturated(t *testing.T) {
	items := []AvatarPileItem{
		{ID: "a", Avatar: Avatar{Shape: "circle", Color: "blue"}, Mood: AvatarMoodWorking},
		{ID: "b", Avatar: Avatar{Shape: "drop", Color: "green"}, Mood: AvatarMoodWaiting},
		{ID: "c", Avatar: Avatar{Shape: "squircle", Color: "pink"}, Mood: AvatarMoodStopped},
	}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	measure := func(expanded bool) float32 {
		var el ui.Element
		tester := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			el = AvatarPile(AvatarPileOptions{
				Key:      "fixed-w-pile",
				Items:    items,
				Size:     22,
				Max:      4,
				Surface:  p.Card.Alpha(0.60),
				Expanded: func() bool { return expanded },
			})
		}, 300, 80)
		tester.Frame()
		assertCleanReactive(t, tester)
		return el.Bounds().W
	}
	wCollapsed, wExpanded := measure(false), measure(true)
	if wCollapsed <= 0 || wCollapsed != wExpanded {
		t.Fatalf("AvatarPile width must stay fixed across hover/expand to prevent text jitter: collapsed=%v expanded=%v", wCollapsed, wExpanded)
	}

	idleSVG := string(buildAgentAvatarSVGBytes("circle", "blue", AvatarMoodIdle, 1))
	stoppedSVG := string(buildAgentAvatarSVGBytes("circle", "blue", AvatarMoodStopped, 1))
	if idleSVG == stoppedSVG || stoppedSVG == "" {
		t.Fatalf("AvatarMoodStopped SVG should desaturate body fill color")
	}
	if origHex := AvatarColorHex("blue"); desaturateHex(origHex, 0.25) == origHex {
		t.Fatalf("desaturateHex(%s, 0.25) should reduce saturation", origHex)
	}
}

func TestAgentAvatarMascotBridgeAllMoodsAndReactiveClean(t *testing.T) {
	cases := []struct {
		mood AvatarMood
		want string
	}{
		{AvatarMoodIdle, "idle"},
		{AvatarMoodWaiting, "listening"},
		{AvatarMoodListening, "listening"},
		{AvatarMoodWorking, "thinking"},
		{AvatarMoodThinking, "thinking"},
		{AvatarMoodWriting, "writing"},
		{AvatarMoodDone, "done"},
		{AvatarMoodFailed, "error"},
		{AvatarMoodError, "error"},
		{AvatarMoodStopped, "stopped"},
	}
	for _, tc := range cases {
		if got := string(MascotStateForMood(tc.mood)); got != tc.want {
			t.Fatalf("MascotStateForMood(%q) = %q, want %q", tc.mood, got, tc.want)
		}
	}

	// 验证 AgentMascot 透传实时 6 态切换、悬停信号与 RoleImage 标签，且 0 Untracked/OwnedWrites/StaticEffects。
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	mood := ui.NewSignal(AvatarMoodThinking)
	hovered := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		AgentMascot("island-lead", Avatar{Shape: "cloud", Color: "violet"}, 24, mood, hovered, "@explore, 思考中")
	}, 96, 64)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleImage, "@explore, 思考中"); !ok {
		t.Fatal("AgentMascot 应暴露 RoleImage 无障碍标签")
	}
	hovered.Set(true)
	tester.Advance(120 * time.Millisecond)
	mood.Set(AvatarMoodWriting)
	tester.Advance(210 * time.Millisecond)
	mood.Set(AvatarMoodListening)
	tester.Advance(210 * time.Millisecond)
	mood.Set(AvatarMoodDone)
	tester.Advance(950 * time.Millisecond)
	if tester.FrameRequested() || tester.Timers() > 0 {
		t.Fatalf("AgentMascot 进入 done 并定格后必须停钟：FrameRequested=%v Timers=%d", tester.FrameRequested(), tester.Timers())
	}
	assertCleanReactive(t, tester)
}

func TestAgentMascotNamedBoolAndNilHostHover(t *testing.T) {
	type customBool bool

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	av := Avatar{Shape: "pebble", Color: "blue"}

	// AgentMascotStatic 在悬停指针移入再移出后：
	// 若 hostHovered=true，视线保持宿主悬停偏移 (0.25, -0.20)；若为 false，则回中 (0, 0)。
	renderSettledAfterLeave := func(build func()) []byte {
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Current().Root().Style(s.Background(p.Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(build)
		}, 96, 96)
		defer tt.Close()
		tt.Frame()
		tt.MoveTo(ui.Point{X: 48, Y: 48})
		tt.Advance(40 * time.Millisecond)
		tt.MoveTo(ui.Point{X: 2, Y: 2})
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		assertCleanReactive(t, tt)
		return bytes.Clone(tt.Image().Pix)
	}

	plainIdle := renderSettledAfterLeave(func() {
		AgentMascotStatic("m-plain-idle", av, 64, AvatarMoodIdle, false, "m")
	})
	plainHover := renderSettledAfterLeave(func() {
		AgentMascotStatic("m-plain-hover", av, 64, AvatarMoodIdle, true, "m")
	})
	namedIdle := renderSettledAfterLeave(func() {
		AgentMascotStatic("m-named-idle", av, 64, AvatarMoodIdle, customBool(false), "m")
	})
	namedHover := renderSettledAfterLeave(func() {
		AgentMascotStatic("m-named-hover", av, 64, AvatarMoodIdle, customBool(true), "m")
	})

	if bytes.Equal(namedIdle, namedHover) {
		t.Fatal("AgentMascotStatic 传入具名 customBool(true) 不应退化为未悬停态")
	}
	if !bytes.Equal(namedHover, plainHover) || !bytes.Equal(namedIdle, plainIdle) {
		t.Fatal("AgentMascotStatic 具名 customBool 渲染像素应与内置 bool 一致")
	}

	var (
		nilFn    func() bool
		nilSig   *ui.Signal[bool]
		nilAsync *ui.Async[bool]
	)
	if !bytes.Equal(renderSettledAfterLeave(func() {
		AgentMascotStatic("m-nil-fn", av, 64, AvatarMoodIdle, nilFn, "m")
	}), plainIdle) {
		t.Fatal("AgentMascotStatic 传入 nil func() bool 应安全退化为未悬停态")
	}
	if !bytes.Equal(renderSettledAfterLeave(func() {
		AgentMascotStatic("m-nil-sig", av, 64, AvatarMoodIdle, nilSig, "m")
	}), plainIdle) {
		t.Fatal("AgentMascotStatic 传入 nil *ui.Signal[bool] 应安全退化为未悬停态")
	}
	if !bytes.Equal(renderSettledAfterLeave(func() {
		AgentMascotStatic("m-nil-async", av, 64, AvatarMoodIdle, nilAsync, "m")
	}), plainIdle) {
		t.Fatal("AgentMascotStatic 传入 nil *ui.Async[bool] 应安全退化为未悬停态")
	}
}
