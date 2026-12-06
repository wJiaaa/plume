package action

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func diffPixels(a, b *image.RGBA) int {
	rect := a.Bounds().Intersect(b.Bounds())
	diffs := 0
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diffs++
			}
		}
	}
	return diffs
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	cp := image.NewRGBA(src.Bounds())
	copy(cp.Pix, src.Pix)
	return cp
}

// TestAnimatedIconHoverMotionAndReducedMode 验证 Lucide Animated 风格分段微动效图标在悬停时真实驱动像素变化、
// 移出后复位，并在 reduced=true 时保持静态零位移。
func TestAnimatedIconHoverMotionAndReducedMode(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	cases := []struct {
		name string
		icon *ui.SVG
	}{
		{"chat", icons.MessagesSquare},
		{"store", icons.Store},
		{"pr", icons.GitPullRequestArrow},
		{"clock", icons.Clock},
		{"gallery", icons.FileImage},
		{"server", icons.Server},
		{"search", icons.Search},
		{"bell", icons.Bell},
		{"download", icons.Download},
		{"settings", icons.Settings},
		{"layers", icons.Layers},
		{"fallback", icons.Plus},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hovered := false
			tt := ui.NewTester(func(c *ui.Context) {
				c.Root().Background(p.Shell).Center().Children(func() {
					AnimatedIcon(c, "anim-"+tc.name, tc.icon, 24, p.Ink, hovered, false)
				})
			}, 64, 64)
			tt.Frame()
			idleImg := cloneRGBA(tt.Image())

			hovered = true
			tt.Frame()
			for range 6 {
				tt.Advance(32 * time.Millisecond)
				tt.Frame()
			}
			hoverImg := cloneRGBA(tt.Image())
			if d := diffPixels(idleImg, hoverImg); d == 0 {
				t.Fatalf("图标 %s 悬停推进动画后像素未变化，微动效未生效", tc.name)
			}

			hovered = false
			tt.Frame()
			for range 30 {
				tt.Advance(50 * time.Millisecond)
				tt.Frame()
			}
			restoredImg := tt.Image()
			if d := diffPixels(idleImg, restoredImg); d != 0 {
				t.Fatalf("图标 %s 移出悬停后未回位到静息态：残留差异像素=%d", tc.name, d)
			}

			// reduced=true 时悬停不应引发任何位移/旋转变化。
			hovered = false
			ttReduced := ui.NewTester(func(c *ui.Context) {
				c.Root().Background(p.Shell).Center().Children(func() {
					AnimatedIcon(c, "anim-red-"+tc.name, tc.icon, 24, p.Ink, hovered, true)
				})
			}, 64, 64)
			ttReduced.Frame()
			redIdle := cloneRGBA(ttReduced.Image())
			hovered = true
			ttReduced.Frame()
			ttReduced.Advance(200 * time.Millisecond)
			ttReduced.Frame()
			if d := diffPixels(redIdle, ttReduced.Image()); d != 0 {
				t.Fatalf("图标 %s reduced=true 悬停时不应产生像素变化：diff=%d", tc.name, d)
			}
		})
	}
}
