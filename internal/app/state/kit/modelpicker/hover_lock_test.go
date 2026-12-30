// hover_lock_test.go 验证共享模型选择器（搜索态 >=8 模型）的鼠标悬停高亮跟随与键盘防抢焦。
package modelpicker

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func samplePickerStripe(img *image.RGBA, r ui.Rect) color.RGBA {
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

func pickerColorDiff(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func TestModelPickerHoverFollowAndKeyboardLock(t *testing.T) {
	opts := samplePickerOptions() // 9 个模型 >= 8，自动开启搜索栏与左侧厂商轨。
	st := &State{}
	// 选最后一个模型，确保前 3 行普通/特殊行均可干净核验悬停背景。
	selectedSig := ui.NewSignal("openai/gpt-5-mini")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "hover-picker-trigger",
				Label:              func() string { return "整理模型" },
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "hover-picker-popover",
			Label:              func() string { return "整理模型" },
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 560, 560)

	tt.Frame()
	if err := tt.Click("整理模型"); err != nil {
		t.Fatalf("点击触发器失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !st.IsOpen() {
		t.Fatal("弹层应已打开")
	}

	rowRect := func(name string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleMenuItem, name)
		if !ok {
			t.Fatalf("找不到模型选择器行 %q，texts=%q", name, tt.Texts())
		}
		return info.Bounds
	}
	r0 := rowRect("整理模型 · 跟随默认模型")
	r1 := rowRect("整理模型 · claude-haiku-5-5")
	r2 := rowRect("整理模型 · claude-opus-5-5")

	img0 := tt.Image()
	bgActiveRef := samplePickerStripe(img0, r0)
	bgIdleRef := samplePickerStripe(img0, r1)
	if pickerColorDiff(bgActiveRef, bgIdleRef) < 8 {
		t.Fatalf("初始第 0 行高亮色(%v)应明显区别于非高亮第 1 行(%v)", bgActiveRef, bgIdleRef)
	}

	// 1. 鼠标依次滑过第 1、2、0 行：Active 与背景色实时跟手。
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
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		if st.Active() != tc.wantIdx {
			t.Fatalf("鼠标移至第 %d 行后 Active 应为 %d，got=%d", tc.wantIdx, tc.wantIdx, st.Active())
		}
		img := tt.Image()
		if got := samplePickerStripe(img, tc.rect); pickerColorDiff(got, bgActiveRef) > 4 {
			t.Fatalf("第 %d 行悬停后背景色应为 %v，got=%v", tc.wantIdx, bgActiveRef, got)
		}
		if got := samplePickerStripe(img, tc.other); pickerColorDiff(got, bgIdleRef) > 4 {
			t.Fatalf("离开行后背景色应为 %v，got=%v", bgIdleRef, got)
		}
	}

	// 2. 停在第 1 行后按键盘 ↓ 切至第 2 行：静止鼠标、重绘、滚屏 rehover 与微抖均不抢焦。
	pt1 := r1.Center()
	tt.MoveTo(pt1)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if st.Active() != 1 {
		t.Fatalf("移至第 1 行后 Active 应为 1，got=%d", st.Active())
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if st.Active() != 2 {
		t.Fatalf("按 ↓ 后 Active 应为 2，got=%d", st.Active())
	}
	st.EnsureScroll().ScrollTo(0, 28)
	tt.Frame()
	st.EnsureScroll().ScrollTo(0, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: pt1.X + 1, Y: pt1.Y})
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if st.Active() != 2 {
		t.Fatalf("键盘锁定时微抖鼠标不应抢焦，Active 应保持 2，got=%d", st.Active())
	}

	// 3. 鼠标真实移动 >= 2px 后立刻重新跟随。
	tt.MoveTo(ui.Point{X: pt1.X + 4, Y: pt1.Y})
	tt.Frame()
	if st.Active() != 1 {
		t.Fatalf("鼠标真实移动 >= 2px 后应立即切回第 1 行，got=%d", st.Active())
	}

	assertCleanReactive(t, tt)
}
