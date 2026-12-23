// clickable_box_colors.go 定义 ClickableBox 的 13 档语义色调、圆角令牌与基于 DarkMix 连续过渡的五态配色解析。
package primitive

import (
	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

// BoxTone 定义可点击盒子的语义外观等级，统一管理常态/悬停/按压/激活/选中/禁用五态配色。
type BoxTone uint8

const (
	ToneGhost         BoxTone = iota // 透明底 → Hover CardHover → Press Elevated（菜单项/列表行/轻按钮）
	ToneSoft                         // Card 浅底 → Hover CardHover → Press Elevated
	ToneCard                         // Card 实底 + Line 描边
	ToneInput                        // Input 实底 + Line 描边（对齐 TextField/Select 输入框表面）
	ToneSecondary                    // CardHover 实底（次操作钮）
	ToneOutline                      // 透明底 + Line 描边
	TonePrimary                      // Ink 实底 + Shell 字（主按钮）
	ToneAccent                       // Accent 实底 + 可读强调前景
	ToneDanger                       // Danger 实底 + 独立可读前景
	ToneDangerGhost                  // 透明底 + Danger 字 → Hover Danger 柔和浅底（危险菜单项）
	ToneDangerOutline                // 透明底 + Danger 描边
	ToneSubtle                       // 透明底 → Active Elevated（侧栏/工具条切换项）
	ToneActiveAccent                 // 透明底 → Active AccentDim + Accent 前景
	ToneBare                         // 纯透明点击热区：零悬停/按压/高亮底色与零描边，保留焦点环与点击交互（缩略图/行底热区）
)

// RadiusToken 定义与 theme.Palette 圆角阶梯对齐的语义圆角令牌。
type RadiusToken uint8

const (
	RadiusNone     RadiusToken = iota
	RadiusXS                   // 6px：微徽章、行内短条
	RadiusSM                   // 8px：小图标钮、紧凑列表行
	RadiusBtn                  // 10px：标准按钮、单行输入框
	RadiusMenuItem             // 8px/10px：菜单项（对齐 RBtn-2 或 RSM）
	RadiusCard                 // 14px：业务卡片与菜单浮层
	RadiusDialog               // 18px：模态弹窗外框
	RadiusPill                 // 999px：全胶囊
)

// ResolveRadius 将语义圆角令牌解析为当前色板的具体像素值。
func ResolveRadius(p theme.Palette, tok RadiusToken) float32 {
	switch tok {
	case RadiusXS:
		return p.RXS
	case RadiusSM:
		return p.RSM
	case RadiusBtn:
		return p.RBtn
	case RadiusMenuItem:
		return p.RSM
	case RadiusCard:
		return p.RCard
	case RadiusDialog:
		return p.RDialog
	case RadiusPill:
		return p.RPill
	default:
		return 0
	}
}

// BoxColors 描述某语义等级在各交互态下的背景、前景与描边颜色集合。
type BoxColors struct {
	Bg, HoverBg, PressBg             s.Color
	Fg, HoverFg, PressFg             s.Color
	Border, HoverBorder, PressBorder s.Color
	HasBorder                        bool
}

// ResolveBoxColors 根据当前色板与交互状态解析 ClickableBox 的五态颜色，全程基于 DarkMix 连续过渡。
func ResolveBoxColors(p theme.Palette, tone BoxTone, active, selected, disabled bool) BoxColors {
	if disabled {
		return resolveDisabledBoxColors(p, tone)
	}
	highlighted := active || selected
	switch tone {
	case TonePrimary:
		return BoxColors{
			Bg: p.Ink, HoverBg: p.Ink.Alpha(0.88), PressBg: p.Ink.Alpha(0.78),
			Fg: p.Shell, HoverFg: p.Shell, PressFg: p.Shell,
		}
	case ToneAccent:
		return resolveAccentBoxColors(p)
	case ToneDanger:
		// 深色默认主题的 p.Danger 为高亮度文字红（#f2555a），直接铺作实底会导致 WCAG 算法退选纯黑字。
		// 非自定义皮肤的深色态下向 p.Shell 语义混色收沉并偏好纯白前景，确保红底白字/白图标清晰克制、对比度 ≥ 4.5:1 且零硬编码色值。
		bg := p.Danger
		if p.DarkMix > 0 && !p.HasSkin {
			bg = bg.MixOklab(p.Shell, 0.24*p.DarkMix)
		}
		return filledBoxColors(p, bg, s.RGB(255, 255, 255))
	case ToneDangerGhost:
		hoverBg := p.Danger.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
		pressBg := p.Danger.Alpha(theme.Lerp(0.16, 0.24, p.DarkMix))
		bg := s.Transparent
		if highlighted {
			bg = hoverBg
		}
		return BoxColors{
			Bg: bg, HoverBg: hoverBg, PressBg: pressBg,
			Fg: p.Danger, HoverFg: p.Danger, PressFg: p.Danger,
		}
	case ToneDangerOutline:
		hoverBg := p.Danger.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix))
		pressBg := p.Danger.Alpha(theme.Lerp(0.14, 0.22, p.DarkMix))
		bg := s.Transparent
		if highlighted {
			bg = hoverBg
		}
		return BoxColors{
			Bg: bg, HoverBg: hoverBg, PressBg: pressBg,
			Fg: p.Danger, HoverFg: p.Danger, PressFg: p.Danger,
			Border: p.Danger.Alpha(0.42), HoverBorder: p.Danger.Alpha(0.62), PressBorder: p.Danger,
			HasBorder: true,
		}
	case ToneSoft:
		bg := p.Card
		if highlighted {
			bg = p.CardHover
		}
		return BoxColors{
			Bg: bg, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
		}
	case ToneCard:
		bg := p.Card
		border := p.Line
		if highlighted {
			bg = p.CardHover
			border = p.LineFloat
		}
		return BoxColors{
			Bg: bg, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
			Border: border, HoverBorder: p.LineFloat, PressBorder: p.LineFloat,
			HasBorder: true,
		}
	case ToneInput:
		border := p.Line
		focusBorder := p.InkFaint.Alpha(0.55)
		if highlighted {
			border = focusBorder
		}
		return BoxColors{
			Bg: p.Input, HoverBg: p.Input, PressBg: p.CardHover,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
			Border: border, HoverBorder: focusBorder, PressBorder: focusBorder,
			HasBorder: true,
		}
	case ToneSecondary:
		bg := p.CardHover
		if highlighted {
			bg = p.Elevated
		}
		return BoxColors{
			Bg: bg, HoverBg: p.Elevated, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
		}
	case ToneOutline:
		bg := s.Transparent
		border := p.Line
		if highlighted {
			bg = p.CardHover
			border = p.LineFloat
		}
		return BoxColors{
			Bg: bg, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
			Border: border, HoverBorder: p.LineFloat, PressBorder: p.LineFloat,
			HasBorder: true,
		}
	case ToneSubtle:
		bg, fg := s.Transparent, p.InkMuted
		if highlighted {
			bg, fg = p.Elevated, p.Ink
		}
		return BoxColors{
			Bg: bg, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: fg, HoverFg: p.Ink, PressFg: p.Ink,
		}
	case ToneActiveAccent:
		if highlighted {
			return BoxColors{
				Bg: p.AccentDim, HoverBg: p.AccentDim, PressBg: p.AccentDim,
				Fg: p.Accent, HoverFg: p.Accent, PressFg: p.Accent,
			}
		}
		return BoxColors{
			Bg: s.Transparent, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
		}
	case ToneBare:
		return BoxColors{
			Bg: s.Transparent,
			Fg: p.Ink,
		}
	default: // ToneGhost
		bg := s.Transparent
		if highlighted {
			bg = p.CardHover
		}
		return BoxColors{
			Bg: bg, HoverBg: p.CardHover, PressBg: p.Elevated,
			Fg: p.Ink, HoverFg: p.Ink, PressFg: p.Ink,
		}
	}
}

// resolveAccentBoxColors 解析实底强调按钮五态配色：
// 非自定义皮肤下，中高饱和度强调色（如默认主题蓝 #339cff / #007aff）直接铺作实底会导致白字对比度不足 4.5:1 而退选纯黑字，
// 因此在 Oklab 空间做最小幅度收沉以保持纯白前景与清晰色相；极浅或高亮色（白、琥珀等，对白对比度 < 2.4）保留原色交由 ReadableInk 选黑字。
func resolveAccentBoxColors(p theme.Palette) BoxColors {
	if p.HasSkin {
		return filledBoxColors(p, p.Accent, p.OnAccent)
	}
	bg := p.Shell.Mix(p.Accent, float32(p.Accent.A)/255)
	bg.A = 255
	shaded, pref := shadeAccentForWhiteInk(bg)
	return filledBoxColors(p, shaded, pref)
}

func shadeAccentForWhiteInk(bg s.Color) (s.Color, s.Color) {
	white := s.RGB(255, 255, 255)
	if theme.ContrastRatio(bg, white) >= 4.5 {
		return bg, white
	}
	if theme.ContrastRatio(bg, white) < 2.4 {
		return bg, s.Color{}
	}
	black := s.RGB(0, 0, 0)
	lo, hi := float32(0), float32(1)
	best := bg
	// 预留 0.1 对比度余量（4.6:1），避免 8-bit sRGB 量化舍入在边界处跌破 WCAG 4.5:1。
	const targetContrast = 4.6
	for range 12 {
		mid := (lo + hi) * 0.5
		cand := bg.MixOklab(black, mid)
		if theme.ContrastRatio(cand, white) >= targetContrast {
			best = cand
			hi = mid
		} else {
			lo = mid
		}
	}
	if theme.ContrastRatio(best, white) >= 4.5 {
		return best, white
	}
	return bg, s.Color{}
}

// filledBoxColors 将各态实底固定合成到 Shell，避免半透明底因宿主表面变化失去小字对比度。
func filledBoxColors(p theme.Palette, background, preferred s.Color) BoxColors {
	bg := p.Shell.Mix(background, float32(background.A)/255)
	bg.A = 255
	fg := theme.ReadableInk(bg, preferred)
	// 交互底色始终向提高现有前景对比度的一端变化，避免悬停时黑白字互换的插值中间态失去可读性。
	target := s.RGB(255, 255, 255)
	if theme.ContrastRatio(fg, s.RGB(0, 0, 0)) > theme.ContrastRatio(fg, target) {
		target = s.RGB(0, 0, 0)
	}
	return BoxColors{
		Bg: bg, HoverBg: bg.Mix(target, 0.10), PressBg: bg.Mix(target, 0.20),
		Fg: fg, HoverFg: fg, PressFg: fg,
	}
}

func resolveDisabledBoxColors(p theme.Palette, tone BoxTone) BoxColors {
	switch tone {
	case TonePrimary, ToneAccent, ToneDanger:
		return BoxColors{
			Bg:        p.Ink.Alpha(theme.Lerp(0.075, 0.11, p.DarkMix)),
			Fg:        p.Ink.Alpha(theme.Lerp(0.38, 0.36, p.DarkMix)),
			Border:    p.LineSoft,
			HasBorder: true,
		}
	case ToneCard, ToneInput, ToneOutline, ToneDangerOutline:
		return BoxColors{Bg: s.Transparent, Fg: p.InkFaint, Border: p.LineSoft, HasBorder: true}
	case ToneSoft, ToneSecondary:
		return BoxColors{Bg: p.Card, Fg: p.InkFaint}
	default:
		return BoxColors{Bg: s.Transparent, Fg: p.InkFaint}
	}
}
