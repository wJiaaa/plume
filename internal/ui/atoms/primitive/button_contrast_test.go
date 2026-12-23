// button_contrast_test.go 验证实底强调与危险按钮在主题、皮肤和交互态下的小字对比度。
package primitive

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func buttonContrast(a, b s.Color) float64 {
	luminance := func(c s.Color) float64 {
		linear := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func TestFilledButtonTextContrastAcrossThemesAndSkins(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, accent := range []s.Color{theme.AccentBlue, theme.AccentAmber, s.RGB(255, 255, 255), s.RGB(0, 0, 0), s.RGB(117, 117, 117)} {
			base := theme.Compute(dark, accent, 0.5)
			skin := theme.ApplySkin(base, theme.SkinOverride{Dark: dark, Accent: accent, OnAccent: accent, Danger: s.RGB(245, 180, 190)})
			custom := theme.ComputeWithColors(dark, accent, 0.5, theme.BaseColors{
				LightBg: s.RGB(240, 218, 230), LightFg: s.RGB(40, 35, 50),
				DarkBg: s.RGB(15, 30, 45), DarkFg: s.RGB(220, 230, 250),
			})
			for _, p := range []theme.Palette{base, skin, custom} {
				for _, tone := range []BoxTone{ToneAccent, ToneDanger} {
					col := ResolveBoxColors(p, tone, false, false, false)
					for _, pair := range [][2]s.Color{{col.Fg, col.Bg}, {col.HoverFg, col.HoverBg}, {col.PressFg, col.PressBg}} {
						// 实际按钮位于 Shell 上，旧实现的透明交互色也须纳入相同的合成计算。
						bg := pair[1]
						alpha := float32(bg.A) / 255
						bg = p.Shell.Mix(bg, alpha)
						bg.A = 255
						if ratio := buttonContrast(pair[0], bg); ratio < 4.5 {
							t.Errorf("dark=%v skin=%v tone=%v fg=%v bg=%v contrast=%.3f", dark, p.HasSkin, tone, pair[0], bg, ratio)
						}
					}
				}
			}
		}
	}
}

func TestFilledButtonRenderedTextAndInteractionContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, tone := range []BoxTone{ToneAccent, ToneDanger} {
			p := theme.Compute(dark, theme.AccentBlue, 0.5)
			p.Reduced = true
			var button ui.Element
			tt := ui.NewTester(func() {
				theme.Bind(ui.NewSignal(p))
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
					button = ClickableBox(ClickableBoxSpec{Key: "filled", Label: func() string { return "MMMM" }, Tone: tone, Radius: RadiusSM, Width: 100, Height: 28,
						Children: func(InteractiveState) { ui.Text("MMMM").Style(s.FontSize(12.5), s.FontWeight(600)) }})
				})
			}, 180, 90)
			t.Cleanup(tt.Close)
			tt.Frame()
			r := button.Bounds()
			point := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			colors := ResolveBoxColors(p, tone, false, false, false)
			check := func(name string, fg, bg s.Color) {
				t.Helper()
				image := tt.Image()
				color := image.RGBAAt(int(r.X+8), int(r.Y+5))
				actualBg := s.RGB(color.R, color.G, color.B)
				if actualBg != bg {
					t.Fatalf("%s dark=%v tone=%v 背景 got=%v want=%v", name, dark, tone, actualBg, bg)
				}
				nearest := float64(1000)
				for y := int(r.Y + 6); y < int(r.Y+r.H-6); y++ {
					for x := int(r.X + 12); x < int(r.X+r.W-12); x++ {
						pixel := image.RGBAAt(x, y)
						distance := math.Abs(float64(pixel.R)-float64(fg.R)) + math.Abs(float64(pixel.G)-float64(fg.G)) + math.Abs(float64(pixel.B)-float64(fg.B))
						nearest = min(nearest, distance)
					}
				}
				if nearest > 3 {
					t.Fatalf("%s dark=%v tone=%v 实际字形未使用前景 %v distance=%.1f", name, dark, tone, fg, nearest)
				}
				if ratio := buttonContrast(fg, actualBg); ratio < 4.5 {
					t.Fatalf("%s 对比度 %.3f", name, ratio)
				}
			}
			check("normal", colors.Fg, colors.Bg)
			tt.MoveTo(point)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			check("hover", colors.HoverFg, colors.HoverBg)
			tt.PressButton(point, 0, 1)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			check("pressed", colors.PressFg, colors.PressBg)
			tt.ReleaseButton(point, 0)
			tt.MoveTo(ui.Point{})
			tt.Frame()
			if got := tt.Untracked(); len(got) > 0 {
				t.Errorf("Untracked=%v", got)
			}
			if got := tt.StaticEffects(); len(got) > 0 {
				t.Errorf("StaticEffects=%v", got)
			}
		}
	}
}

func TestAccentButtonShadesChromaticAccentsForWhiteInk(t *testing.T) {
	white := s.RGB(255, 255, 255)
	black := s.RGB(0, 0, 0)
	whiteInkAccents := []struct {
		name  string
		color s.Color
	}{
		{name: "AccentBlue", color: theme.AccentBlue},
		{name: "AccentViolet", color: theme.AccentViolet},
		{name: "AccentEmerald", color: theme.AccentEmerald},
		{name: "AccentRose", color: theme.AccentRose},
	}
	for _, pr := range theme.LightAppearancePresets {
		whiteInkAccents = append(whiteInkAccents, struct {
			name  string
			color s.Color
		}{name: "Light-" + pr.ID, color: theme.ParseHexOr(pr.Accent, theme.AccentBlue)})
	}
	for _, pr := range theme.DarkAppearancePresets {
		col := theme.ParseHexOr(pr.Accent, theme.AccentBlue)
		if theme.ContrastRatio(col, white) >= 2.4 {
			whiteInkAccents = append(whiteInkAccents, struct {
				name  string
				color s.Color
			}{name: "Dark-" + pr.ID, color: col})
		}
	}
	for _, dark := range []bool{false, true} {
		for _, tc := range whiteInkAccents {
			p := theme.Compute(dark, tc.color, 0.5)
			col := ResolveBoxColors(p, ToneAccent, false, false, false)
			if col.Fg != white {
				t.Errorf("dark=%v accent=%s 实底强调按钮应使用纯白前景 got=%v bg=%v", dark, tc.name, col.Fg, col.Bg)
			}
			for _, pair := range [][2]s.Color{{col.Fg, col.Bg}, {col.HoverFg, col.HoverBg}, {col.PressFg, col.PressBg}} {
				if ratio := buttonContrast(pair[0], pair[1]); ratio < 4.5 {
					t.Errorf("dark=%v accent=%s 对比度不足 fg=%v bg=%v ratio=%.3f", dark, tc.name, pair[0], pair[1], ratio)
				}
			}
		}
		for _, bright := range []s.Color{s.RGB(255, 255, 255), theme.AccentAmber} {
			p := theme.Compute(dark, bright, 0.5)
			col := ResolveBoxColors(p, ToneAccent, false, false, false)
			if col.Bg != bright || col.Fg != black {
				t.Errorf("dark=%v bright=%v 高亮强调色应保持原色与纯黑前景 gotBg=%v gotFg=%v", dark, bright, col.Bg, col.Fg)
			}
		}
	}
}
