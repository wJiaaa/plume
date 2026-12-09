// remount_test.go 回归测试 MyGo 1.0 响应式主题在明暗渐变与热切 ReduceMotion 期间零重建保活浮层及正常 Exit 退场。
package theme

import (
	"bytes"
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

func countDistinctColors(img *image.RGBA, r ui.Rect) int {
	if img == nil || r.W <= 2 || r.H <= 2 {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+2)
	y0 := max(b.Min.Y, int(r.Y)+2)
	x1 := min(b.Max.X, int(r.X+r.W)-2)
	y1 := min(b.Max.Y, int(r.Y+r.H)-2)
	seen := make(map[color.RGBA]struct{}, 32)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			seen[img.RGBAAt(x, y)] = struct{}{}
		}
	}
	return len(seen)
}

func TestReactiveThemeZeroRebuildPreservesOverlayAndNormalExit(t *testing.T) {
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	overlayOpen := ui.NewSignal(true)

	var buildCount int

	tt := ui.NewTester(func() {
		c := ui.Current()
		res := NewResolver(func() Target {
			return Target{
				Dark:     darkSig.Get(),
				Accent:   AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		Bind(res)
		buildCount++
		c.Root().Style(s.Background(ColorOf(res, func(cur Palette) s.Color { return cur.Shell })))
		ui.Box().Key("base").Style(s.Width(s.Fill), s.Height(s.Fill))

		ui.Show(overlayOpen, func() {
			ui.Overlay(func() {
				card := ui.Column().Key("ov-card").Style(
					s.Position(s.Absolute), s.Left(40), s.Top(40), s.Width(200), s.Height(100),
					s.Padding(12), s.Gap(6), s.BorderWidth(1),
					StyleOf(res, func(cur Palette) s.Attr {
						return s.Of(s.Radius(cur.RCard), s.Background(cur.Float), s.BorderColor(cur.LineFloat))
					}),
				)
				ApplyMotion(card, motion.PopoverSpec())
				card.Children(func() {
					ui.Text("主题零重建保活文本").Style(s.FontSize(14), s.TextColor(ColorOf(res, func(cur Palette) s.Color { return cur.Ink })))
					ui.Box().Style(s.Width(40), s.Height(14), s.Radius(4), s.Background(ColorOf(res, func(cur Palette) s.Color { return cur.Accent })))
				})
			})
		})
	}, 400, 260)

	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()

	if buildCount != 1 {
		t.Fatalf("初始挂载应只构建 1 次，got=%d", buildCount)
	}

	// 1. 热切 ReduceMotion 不得触发重建。
	reducedSig.Set(true)
	tt.Frame()
	reducedSig.Set(false)
	tt.Frame()
	if buildCount != 1 {
		t.Fatalf("热切 ReduceMotion 不应重建根树，buildCount=%d", buildCount)
	}

	// 2. 触发浅→深主题渐变：全过程 0 重建，overlay 卡片保持完整绘制。
	cardRect := ui.Rect{X: 40, Y: 40, W: 200, H: 100}
	darkSig.Set(true)
	for step := range 16 {
		tt.Advance(16 * time.Millisecond)
		if n := countDistinctColors(tt.Image(), cardRect); n < 5 {
			t.Fatalf("浅→深过渡第 %d 帧浮层卡片出现白盒/空壳：distinctColors=%d", step, n)
		}
	}
	if buildCount != 1 {
		t.Fatalf("主题过渡期间根树应保持 0 重建，buildCount=%d", buildCount)
	}

	// 3. 稳态后正常关闭 overlay：仍应平滑播放 Exit 退场动画，并在退场结束后完全还原底图。
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	settledWithCard := bytes.Clone(tt.Image().Pix)
	overlayOpen.Set(false)
	tt.Advance(40 * time.Millisecond)
	midExitPix := bytes.Clone(tt.Image().Pix)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	emptyBgPix := bytes.Clone(tt.Image().Pix)

	if bytes.Equal(midExitPix, emptyBgPix) {
		t.Fatal("正常关闭浮层 40ms 时应仍处于 Exit 淡出途中，不应被误剥离 Exit")
	}
	if bytes.Equal(settledWithCard, emptyBgPix) {
		t.Fatal("浮层关闭后像素应回到空背景")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在 Untracked 读取: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在 StaticEffects: %v", se)
	}
}
