package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestResolveReadHighlightColorsAcrossDiverseThemes(t *testing.T) {
	cases := []struct {
		name string
		pal  Palette
	}{
		{
			name: "default-light",
			pal:  Palette{Shell: s.RGB(255, 255, 255), Ink: s.RGB(26, 26, 26), Accent: s.RGB(37, 99, 235), Warning: s.RGB(217, 119, 6), DarkMix: 0},
		},
		{
			name: "default-dark",
			pal:  Palette{Shell: s.RGB(25, 25, 25), Ink: s.RGB(245, 245, 245), Accent: s.RGB(96, 165, 250), Warning: s.RGB(245, 158, 11), DarkMix: 1},
		},
		{
			name: "warm-sepia-light",
			pal:  Palette{Shell: s.RGB(248, 243, 232), Ink: s.RGB(56, 44, 34), Accent: s.RGB(180, 96, 44), Warning: s.RGB(194, 120, 3), DarkMix: 0},
		},
		{
			name: "dracula-dark",
			pal:  Palette{Shell: s.RGB(40, 42, 54), Ink: s.RGB(248, 248, 242), Accent: s.RGB(189, 147, 249), Warning: s.RGB(255, 184, 108), DarkMix: 1},
		},
		{
			name: "monochrome-light",
			pal:  Palette{Shell: s.RGB(255, 255, 255), Ink: s.RGB(18, 18, 18), Accent: s.RGB(20, 20, 20), Warning: s.RGB(180, 120, 20), DarkMix: 0},
		},
		{
			name: "monochrome-dark",
			pal:  Palette{Shell: s.RGB(18, 18, 18), Ink: s.RGB(245, 245, 245), Accent: s.RGB(245, 245, 245), Warning: s.RGB(235, 175, 65), DarkMix: 1},
		},
		{
			name: "neon-yellow-accent-light",
			pal:  Palette{Shell: s.RGB(255, 255, 255), Ink: s.RGB(24, 24, 24), Accent: s.RGB(255, 238, 0), Warning: s.RGB(245, 158, 11), DarkMix: 0},
		},
		{
			name: "mid-transition-half-darkmix",
			pal:  Palette{Shell: s.RGB(140, 140, 140), Ink: s.RGB(20, 20, 20), Accent: s.RGB(66, 132, 242), Warning: s.RGB(230, 138, 8), DarkMix: 0.5},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			active := ResolveReadHighlightColors(tc.pal, false)
			dimmed := ResolveReadHighlightColors(tc.pal, true)

			if active.SentenceBg.A == 0 || active.FocusBg.A == 0 {
				t.Fatalf("活跃朗读底色不得透明: %+v", active)
			}
			if active.FocusBg.A <= active.SentenceBg.A {
				t.Fatalf("焦点底色浓度应高于句底浓度: focusA=%d sentA=%d", active.FocusBg.A, active.SentenceBg.A)
			}
			if dimmed.SentenceBg.A >= active.SentenceBg.A || dimmed.FocusBg.A >= active.FocusBg.A {
				t.Fatalf("暂停态底色应柔和低于活跃态: active=%+v dimmed=%+v", active, dimmed)
			}
			if active.SummaryBorder.A == 0 || active.SummaryBg.A == 0 {
				t.Fatalf("特殊总结块配色不得透明: %+v", active)
			}
			// 校验特殊块徽章文字可读性 >= 4.5:1。
			badgeRatio := ContrastRatio(active.SummaryBadgeBg, active.SummaryBadgeText)
			if badgeRatio < 4.5 {
				t.Fatalf("特殊块徽章文字对比度不足 4.5:1: got=%.2f bg=%+v fg=%+v", badgeRatio, active.SummaryBadgeBg, active.SummaryBadgeText)
			}
			// 校验焦点高亮区域正文可读性（AAA 主题力保 >= 5.5:1，常规主题 >= 4.5:1）。
			baseCR := ContrastRatio(tc.pal.Shell, tc.pal.Ink)
			if baseCR >= 4.5 {
				effBg := compositeOver(active.FocusBg, tc.pal.Shell, float32(active.FocusBg.A)/255.0)
				textCol := tc.pal.Ink
				if active.FocusText.IsSet() {
					textCol = active.FocusText
				}
				wantMin := 4.5
				if baseCR >= 7.0 {
					wantMin = 5.5
				}
				if r := ContrastRatio(effBg, textCol); r < wantMin {
					t.Fatalf("焦点高亮区正文对比度不足 %.1f:1: got=%.2f effBg=%+v text=%+v", wantMin, r, effBg, textCol)
				}
			}
		})
	}
}
