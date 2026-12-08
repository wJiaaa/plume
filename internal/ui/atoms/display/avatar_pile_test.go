package display

import (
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
				c.Root().Style(s.Background(p.Shell))
				AvatarPile(p, AvatarPileOptions{
					Key:      "test-pile",
					Items:    items,
					FocusID:  "t4",
					Size:     26,
					Max:      3,
					Surface:  p.Card,
					Expanded: expanded,
					Reduced:  true,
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
			c.Root().Style(s.Background(p.Shell))
			AgentAvatarAnimated("anim-av", av, 22, mood, p, hovered)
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
			el = AvatarPile(p, AvatarPileOptions{
				Key: "fixed-w-pile", Items: items, Size: 22, Max: 4,
				Surface: p.Card.Alpha(0.60), Expanded: expanded, Reduced: true,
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
