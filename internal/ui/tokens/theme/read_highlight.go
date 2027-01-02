// read_highlight.go 提供朗读与跟读定位高亮的全主题自适应配色与 WCAG 对比度护栏纯函数。
package theme

import (
	"math"

	s "github.com/egoist/mygo/style"
)

// ReadHighlightPalette 描述朗读实时高亮（普通正文双层羽化带与特殊总结块专属光晕）在当前主题下的安全配色。
type ReadHighlightPalette struct {
	SentenceBg       s.Color // 当前朗读句的柔和左右虚化底色
	FocusBg          s.Color // 当前朗读词/短语的二层动态变数焦点底色
	FocusText        s.Color // 仅在默认正文色于 FocusBg 上对比不足 4.5:1 时启用的安全前景色
	SummaryBg        s.Color // 非正文特殊块（表格/代码块/图片/公式）口播概括时的专属柔和底光
	SummaryBorder    s.Color // 非正文特殊块口播概括时的柔和圆角轮廓边框色
	SummaryBadgeBg   s.Color // 特殊块概括徽章底色
	SummaryBadgeText s.Color // 特殊块概括徽章前景色（保证 >= 4.5:1 可读性）
}

// compositeOver 按标准 Porter-Duff Source-Over 将带透明度的前景色合成到不透明画布色上。
func compositeOver(fg, bg s.Color, alpha float32) s.Color {
	if alpha <= 0 {
		return bg
	}
	if alpha >= 1 {
		return s.RGB(fg.R, fg.G, fg.B)
	}
	inv := 1 - alpha
	clampU8 := func(v float32) uint8 {
		r := math.Round(float64(v))
		if r < 0 {
			return 0
		}
		if r > 255 {
			return 255
		}
		return uint8(r)
	}
	return s.RGB(
		clampU8(float32(fg.R)*alpha+float32(bg.R)*inv),
		clampU8(float32(fg.G)*alpha+float32(bg.G)*inv),
		clampU8(float32(fg.B)*alpha+float32(bg.B)*inv),
	)
}

func colorChroma(c s.Color) float64 {
	mx := max(c.R, max(c.G, c.B))
	mn := min(c.R, min(c.G, c.B))
	return float64(mx-mn) / 255.0
}

// resolveSafeHighlightTint 从候选强调色推导与当前画布有足够区分度、且不刺眼的温润基色。
func resolveSafeHighlightTint(candidate, canvas, ink, fallback s.Color, darkMix float32) s.Color {
	tint := candidate
	if !tint.IsSet() || tint.A == 0 {
		tint = fallback
	}
	if !tint.IsSet() || tint.A == 0 {
		tint = ink
	}
	// 若主题强调色几乎贴近画布底色，向对比更清晰的回退色与正文墨色轻柔借调，保证标注在任意自定义皮肤下都清晰可见。
	if ContrastRatio(tint, canvas) < 1.35 {
		alt := fallback
		if !alt.IsSet() || alt.A == 0 || ContrastRatio(alt, canvas) < 1.35 {
			alt = ink
		}
		tint = tint.Mix(alt, 0.72)
	}
	// 对极高饱和荧光色做轻度纸感柔化，避免在浅色白底或深色暗底上出现刺眼荧光边。
	if colorChroma(tint) > 0.75 {
		tint = tint.Mix(ink, Lerp(0.14, 0.08, darkMix))
	}
	return s.RGB(tint.R, tint.G, tint.B)
}

// ResolveReadHighlightColors 按当前色板（连续 DarkMix 插值，零布尔硬切）计算普通朗读与特殊总结块的安全舒适配色。
// dimmed 为真表示暂停留驻态，自动柔化各层底光浓度；内建 WCAG 4.5:1 对比度自检护栏，适配浅/深/暖纸/彩色/黑白等所有主题。
func ResolveReadHighlightColors(cur Palette, dimmed bool) ReadHighlightPalette {
	d := cur.DarkMix
	canvas := cur.Shell
	if !canvas.IsSet() || canvas.A == 0 {
		canvas = s.RGB(255, 255, 255).Mix(s.RGB(25, 25, 25), d)
	}
	ink := cur.Ink
	if !ink.IsSet() || ink.A == 0 {
		ink = s.RGB(26, 26, 26).Mix(s.RGB(245, 245, 245), d)
	}

	accentTint := resolveSafeHighlightTint(cur.Accent, canvas, ink, cur.Warning, d)
	isMonochromeAccent := colorChroma(accentTint) < 0.10 && ContrastRatio(accentTint, canvas) >= 6.0

	sentAlpha := Lerp(0.12, 0.17, d)
	focusAlpha := Lerp(0.24, 0.29, d)
	if isMonochromeAccent {
		// 单色黑白极简主题下强调色接近纯黑/纯白，收敛透明度呈现温润纸灰层次，避免生硬死黑块。
		sentAlpha = Lerp(0.075, 0.12, d)
		focusAlpha = Lerp(0.155, 0.21, d)
	}
	if dimmed {
		sentAlpha *= 0.56
		focusAlpha *= 0.58
	}

	// 正文高可读性护栏：基础主题本身达 AAA（>=7:1）时力保词焦点区 >=5.6:1（确保 Dracula/彩色深色也极度清透），
	// 常规主题严守 WCAG AA >=4.5:1；优先收敛焦点底色浓度以保留原排版色，仅极端低对比主题补安全前景色。
	var focusText s.Color
	baseContrast := ContrastRatio(canvas, ink)
	targetContrast := 4.5
	if baseContrast >= 7.0 {
		targetContrast = 5.6
	}
	effFocus := compositeOver(accentTint, canvas, focusAlpha)
	if baseContrast >= 4.5 && ContrastRatio(effFocus, ink) < targetContrast {
		minFocus := sentAlpha + 0.045
		for step := 0; step < 10 && focusAlpha > minFocus; step++ {
			focusAlpha = max(minFocus, focusAlpha-0.022)
			effFocus = compositeOver(accentTint, canvas, focusAlpha)
			if ContrastRatio(effFocus, ink) >= targetContrast {
				break
			}
		}
		if ContrastRatio(effFocus, ink) < 4.5 {
			focusText = ReadableInk(effFocus, ink)
		}
	}

	// 特殊总结块（表格/代码块/图片/公式口播概括）采用与普通正文区分开的暖琥珀/语义双色调，一眼辨识「正在概括」。
	summaryBase := cur.Warning
	if !summaryBase.IsSet() || summaryBase.A == 0 {
		summaryBase = accentTint
	} else {
		summaryBase = summaryBase.Mix(accentTint, 0.18)
	}
	summaryTint := resolveSafeHighlightTint(summaryBase, canvas, ink, accentTint, d)
	sumBgAlpha := Lerp(0.065, 0.105, d)
	sumBorderAlpha := Lerp(0.42, 0.54, d)
	badgeBgAlpha := Lerp(0.18, 0.26, d)
	if dimmed {
		sumBgAlpha *= 0.55
		sumBorderAlpha *= 0.60
		badgeBgAlpha *= 0.68
	}
	badgeSolid := compositeOver(summaryTint, canvas, badgeBgAlpha)
	badgeText := ensureBadgeReadable(summaryTint, badgeSolid, ink, canvas, d)

	return ReadHighlightPalette{
		SentenceBg:       accentTint.Alpha(sentAlpha),
		FocusBg:          accentTint.Alpha(focusAlpha),
		FocusText:        focusText,
		SummaryBg:        summaryTint.Alpha(sumBgAlpha),
		SummaryBorder:    summaryTint.Alpha(sumBorderAlpha),
		SummaryBadgeBg:   badgeSolid,
		SummaryBadgeText: badgeText,
	}
}

func ensureBadgeReadable(tint, badgeBg, ink, canvas s.Color, darkMix float32) s.Color {
	preferred := tint.Mix(ink, Lerp(0.58, 0.42, darkMix))
	if ContrastRatio(badgeBg, preferred) >= 4.5 {
		return preferred
	}
	if ContrastRatio(badgeBg, ink) >= 4.5 {
		return ink
	}
	_ = canvas
	return ReadableInk(badgeBg, ink)
}
