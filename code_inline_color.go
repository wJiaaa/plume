// code_inline_color.go 实现行内代码三模式（跟界面/跟代码主题/自定义）配色解析与 WCAG AA 对比度自动字色算法。
package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/form"
)

const (
	inlineCodeModeApp    = "app"
	inlineCodeModeSyntax = "syntax"
	inlineCodeModeCustom = "custom"

	defaultInlineCodeLightBg = "#F4F4F5"
	defaultInlineCodeLightFg = "#1C1C21"
	defaultInlineCodeDarkBg  = "#242424"
	defaultInlineCodeDarkFg  = "#EDEDED"
)

type inlineRGBColor struct {
	r, g, b int
}

type inlineHSLColor struct {
	h, s, l float64
}

// readableInk 保留底色色相并分别向深浅两头迭代，挑选满足 WCAG AA（>=4.5）且对比度更高的可读字色。
func readableInk(background string) string {
	rgb, ok := parseHexRGB(background)
	if !ok {
		return "#1A1C1F"
	}
	hsl := rgbToHSL(rgb)
	deep := settleReadableInk(rgb, inlineHSLColor{h: hsl.h, s: min(hsl.s*1.6, 0.85), l: 0.12}, -0.03)
	pale := settleReadableInk(rgb, inlineHSLColor{h: hsl.h, s: min(hsl.s*0.9, 0.35), l: 0.93}, 0.03)
	if contrastRatio(rgb, deep) >= contrastRatio(rgb, pale) {
		return formatHexRGB(deep)
	}
	return formatHexRGB(pale)
}

func parseHexRGB(hex string) (inlineRGBColor, bool) {
	norm, ok := form.CanonicalHex(hex)
	if !ok {
		return inlineRGBColor{}, false
	}
	v, err := strconv.ParseUint(norm[1:], 16, 32)
	if err != nil {
		return inlineRGBColor{}, false
	}
	return inlineRGBColor{
		r: int((v >> 16) & 0xff),
		g: int((v >> 8) & 0xff),
		b: int(v & 0xff),
	}, true
}

func formatHexRGB(c inlineRGBColor) string {
	clamp := func(v int) int { return min(255, max(0, v)) }
	return fmt.Sprintf("#%02X%02X%02X", clamp(c.r), clamp(c.g), clamp(c.b))
}

func settleReadableInk(bg inlineRGBColor, from inlineHSLColor, step float64) inlineRGBColor {
	ink := hslToRGB(from)
	for l := from.l; contrastRatio(bg, ink) < 4.5 && l > 0 && l < 1; {
		l = min(1, max(0, l+step))
		ink = hslToRGB(inlineHSLColor{h: from.h, s: from.s, l: l})
	}
	return ink
}

func contrastRatio(a, b inlineRGBColor) float64 {
	la := relativeLuminance(a)
	lb := relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(c inlineRGBColor) float64 {
	ch := func(v int) float64 {
		x := float64(v) / 255.0
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.r) + 0.7152*ch(c.g) + 0.0722*ch(c.b)
}

func rgbToHSL(c inlineRGBColor) inlineHSLColor {
	r := float64(c.r) / 255.0
	g := float64(c.g) / 255.0
	b := float64(c.b) / 255.0
	hi := max(r, max(g, b))
	lo := min(r, min(g, b))
	l := (hi + lo) / 2.0
	delta := hi - lo
	if delta == 0 {
		return inlineHSLColor{0, 0, l}
	}
	s := delta / (1.0 - math.Abs(2.0*l-1.0))
	var h float64
	switch hi {
	case r:
		h = 60.0 * math.Mod((g-b)/delta, 6.0)
	case g:
		h = 60.0 * ((b-r)/delta + 2.0)
	default:
		h = 60.0 * ((r-g)/delta + 4.0)
	}
	h = math.Mod(h+360.0, 360.0)
	return inlineHSLColor{h, s, l}
}

func hslToRGB(hsl inlineHSLColor) inlineRGBColor {
	c := (1.0 - math.Abs(2.0*hsl.l-1.0)) * hsl.s
	x := c * (1.0 - math.Abs(math.Mod(hsl.h/60.0, 2.0)-1.0))
	m := hsl.l - c/2.0
	var r, g, b float64
	switch {
	case hsl.h < 60:
		r, g, b = c, x, 0
	case hsl.h < 120:
		r, g, b = x, c, 0
	case hsl.h < 180:
		r, g, b = 0, c, x
	case hsl.h < 240:
		r, g, b = 0, x, c
	case hsl.h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return inlineRGBColor{
		r: int(math.Round((r + m) * 255.0)),
		g: int(math.Round((g + m) * 255.0)),
		b: int(math.Round((b + m) * 255.0)),
	}
}

// inlineCodeThemeSpec 描述行内代码配色偏好，供 Markdown 主题缓存键与渲染共用。
type inlineCodeThemeSpec struct {
	mode    string
	lightBg string
	lightFg string
	darkBg  string
	darkFg  string
}

func (p preferences) inlineCodeSpec() inlineCodeThemeSpec {
	return inlineCodeThemeSpec{
		mode:    p.inlineCodeMode(),
		lightBg: p.inlineCodeLightBg(),
		lightFg: p.inlineCodeLightFg(),
		darkBg:  p.inlineCodeDarkBg(),
		darkFg:  p.inlineCodeDarkFg(),
	}
}

// resolveInlineCodeColors 按当前明暗混合度与行内代码模式计算最终底色与字色。
func resolveInlineCodeColors(p palette, fallbackCodeBg ui.Color, lightSpec, darkSpec codeThemeSpec, inline inlineCodeThemeSpec) (bg, fg ui.Color) {
	switch inline.mode {
	case inlineCodeModeSyntax:
		lBaseBg, dBaseBg := fallbackCodeBg, fallbackCodeBg
		lBaseFg, dBaseFg := p.ink, p.ink
		if !lightSpec.inherit {
			lBaseBg = ui.Hex(lightSpec.background)
			lBaseFg = ui.Hex(lightSpec.foreground)
		}
		if !darkSpec.inherit {
			dBaseBg = ui.Hex(darkSpec.background)
			dBaseFg = ui.Hex(darkSpec.foreground)
		}
		lBg := lBaseBg.Mix(lBaseFg, 0.08)
		dBg := dBaseBg.Mix(dBaseFg, 0.08)
		return mixCodeColor(lBg, dBg, p.darkMix), mixCodeColor(lBaseFg, dBaseFg, p.darkMix)
	case inlineCodeModeCustom:
		lBg := ui.Hex(inline.lightBg)
		lFg := ui.Hex(inline.lightFg)
		dBg := ui.Hex(inline.darkBg)
		dFg := ui.Hex(inline.darkFg)
		return mixCodeColor(lBg, dBg, p.darkMix), mixCodeColor(lFg, dFg, p.darkMix)
	default:
		bg = p.inlineCodeBg
		if bg.A == 0 {
			bg = p.ink.Alpha(lerpFloat32(0.075, 0.10, p.darkMix))
		}
		fg = p.inlineCodeFg
		if fg.A == 0 {
			fg = p.ink
		}
		return bg, fg
	}
}
