// command_menu_hover_regression_test.go 回归测试 L2 CommandMenu 悬停跟随、重建不复位与键盘防抢焦。
package overlay

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func sampleCmdMenuStripe(img *image.RGBA, r ui.Rect) color.RGBA {
	y := min(img.Bounds().Max.Y-1, max(img.Bounds().Min.Y, int(r.Y)+3))
	x0 := max(img.Bounds().Min.X, int(r.X)+14)
	x1 := min(img.Bounds().Max.X-1, int(r.X+r.W)-14)
	counts := map[color.RGBA]int{}
	var best color.RGBA
	bestN := 0
	for x := x0; x <= x1; x++ {
		c := img.RGBAAt(x, y)
		counts[c]++
		if counts[c] > bestN {
			bestN = counts[c]
			best = c
		}
	}
	return best
}

func cmdMenuColorDiff(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func TestCommandMenuHoverFollowAndKeyboardLock(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	items := sampleCommandMenuItems()
	activeSig := ui.NewSignal(0)
	var anchor ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
		})
		ui.Dynamic(func() {
			theme.With(p, func() {
				CommandMenu(CommandMenuSpec{
					Key:         "test-cmd-hover",
					Anchor:      anchor,
					Width:       CommandMenuDefaultWidth,
					HeaderTitle: "命令",
					FooterHints: "↑↓ 选择 · Tab/Enter 确认",
					ShowGroups:  true,
					Items:       func() []CommandMenuItem { return items },
					Active:      func() int { return activeSig.Get() },
					OnHover: func(idx int) {
						activeSig.Set(idx)
					},
				})
			})
		})
	}, 760, 520)

	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	rowRect := func(label string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleMenuItem, label)
		if !ok {
			t.Fatalf("找不到命令菜单项 %q，texts=%q", label, tt.Texts())
		}
		return info.Bounds
	}
	r0 := rowRect("/clear")
	r1 := rowRect("/compact")
	r2 := rowRect("/git:commit")

	img0 := tt.Image()
	bgActiveRef := sampleCmdMenuStripe(img0, r0)
	bgIdleRef := sampleCmdMenuStripe(img0, r1)
	if cmdMenuColorDiff(bgActiveRef, bgIdleRef) < 8 {
		t.Fatalf("初始第 0 行高亮色(%v)应明显区别于非高亮第 1 行(%v)", bgActiveRef, bgIdleRef)
	}

	// 1. 鼠标依次滑过第 1、2、0 行：active 与真实背景色实时跟随（即使外层 Dynamic 每次重建也不复位失效）。
	for _, tc := range []struct {
		wantIdx int
		rect    ui.Rect
		other   ui.Rect
	}{
		{1, r1, r0},
		{2, r2, r1},
		{0, r0, r2},
	} {
		tt.MoveTo(tc.rect.Center())
		tt.Frame()
		if activeSig.Peek() != tc.wantIdx {
			t.Fatalf("鼠标移至第 %d 行后 Active 应为 %d，got=%d", tc.wantIdx, tc.wantIdx, activeSig.Peek())
		}
		img := tt.Image()
		if got := sampleCmdMenuStripe(img, tc.rect); cmdMenuColorDiff(got, bgActiveRef) > 4 {
			t.Fatalf("第 %d 行悬停后背景色应为 %v，got=%v", tc.wantIdx, bgActiveRef, got)
		}
		if got := sampleCmdMenuStripe(img, tc.other); cmdMenuColorDiff(got, bgIdleRef) > 4 {
			t.Fatalf("离开行后背景色应恢复为 %v，got=%v", bgIdleRef, got)
		}
	}

	// 2. 鼠标停在第 1 行不动，外部（键盘）切至第 2 行并触发重绘：静止鼠标不抢焦。
	pt1 := r1.Center()
	tt.MoveTo(pt1)
	tt.Frame()
	if activeSig.Peek() != 1 {
		t.Fatalf("移至第 1 行后 Active 应为 1，got=%d", activeSig.Peek())
	}
	activeSig.Set(2)
	tt.Frame()
	tt.Frame()
	if activeSig.Peek() != 2 {
		t.Fatalf("外部键盘切至第 2 行后静止鼠标不应抢焦，got=%d", activeSig.Peek())
	}

	// 3. 鼠标再移动 >= 2px：立即重新跟随。
	tt.MoveTo(ui.Point{X: pt1.X + 4, Y: pt1.Y})
	tt.Frame()
	if activeSig.Peek() != 1 {
		t.Fatalf("鼠标移动 >= 2px 后应重新跟随第 1 行，got=%d", activeSig.Peek())
	}

	assertNoReactiveIssues(t, tt)
}
