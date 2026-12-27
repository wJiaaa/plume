// palette_custom.go 提供可选自定义浅/深背景与前景色（BaseColors）的色板派生与 Oklab 平滑插值支持。
package theme

import s "github.com/egoist/mygo/style"

// BaseColors 描述用户在外观页自定义的浅色/深色背景与前景色；Alpha==0 的通道自动回退 Plume 出厂基底色。
type BaseColors struct {
	LightBg s.Color
	LightFg s.Color
	DarkBg  s.Color
	DarkFg  s.Color
}

// HasCustom 报告是否存在任一非零自定义基底色。
func (b BaseColors) HasCustom() bool {
	return b.LightBg.A > 0 || b.LightFg.A > 0 || b.DarkBg.A > 0 || b.DarkFg.A > 0
}

// ResolvePair 返回指定明暗模式下的最终基底背景色与前景色。
func (b BaseColors) ResolvePair(dark bool) (bg, fg s.Color) {
	if dark {
		bg = s.Hex(DefaultDarkBgHex)
		fg = s.Hex(DefaultDarkFgHex)
		if b.DarkBg.A > 0 {
			bg = b.DarkBg
		}
		if b.DarkFg.A > 0 {
			fg = b.DarkFg
		}
		return bg, fg
	}
	bg = s.Hex(DefaultLightBgHex)
	fg = s.Hex(DefaultLightFgHex)
	if b.LightBg.A > 0 {
		bg = b.LightBg
	}
	if b.LightFg.A > 0 {
		fg = b.LightFg
	}
	return bg, fg
}

// ComputeWithColors 在可选自定义浅/深基底色之上计算完整语义色板；base 全零时结果与 Compute 完全一致。
// 深浅两分支均复用 Compute 生成的默认语义色底板（含 Chart2/Chart3/Chart5 与圆角阶梯），仅覆写受自定义基底色影响的字段。
func ComputeWithColors(dark bool, accent s.Color, contrast float64, base BaseColors) Palette {
	p := Compute(dark, accent, contrast)
	if !base.HasCustom() {
		return p
	}
	k := float32(0.5 + contrast)
	bg, fg := base.ResolvePair(dark)
	p.HasCustomColors = true
	if dark {
		// 因为深色下各层级统一向前景提亮以保持对话主区（Shell）最深，所以外圈底色略浅于 Shell。
		windowBg := bg.Mix(fg, 0.03*k)
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		floatCol := bg.Mix(fg, 0.10*k)
		cardCol := bg.Mix(fg, 0.03)
		cardHoverCol := fg.Alpha(0.075)
		lineSoftCol := bg.Mix(fg, 0.05*k)
		inkMuted := bg.Mix(fg, 0.72)

		p.WindowBg = windowBg
		p.WindowTint = windowBg.Alpha(0.76)
		p.Shell = bg
		p.Sidebar = sidebarBase
		p.SidebarSurface = sidebarSurface
		p.Card = cardCol
		p.CardHover = cardHoverCol
		p.Elevated = fg.Alpha(0.15)
		p.Input = bg.Mix(fg, 0.035*k)
		p.Float = floatCol
		p.Line = bg.Mix(fg, 0.075*k)
		p.LineSoft = lineSoftCol
		p.LineFloat = fg.Alpha(0.10)
		p.SettingsBg = bg
		p.SettingsNav = sidebarBase
		p.SettingsNavActive = cardHoverCol
		p.SettingsNavHover = cardHoverCol
		p.SettingsCard = cardCol
		p.SettingsBorder = lineSoftCol
		p.SettingsCardBorder = lineSoftCol
		p.Ink = fg
		p.InkMuted = inkMuted
		p.InkFaint = bg.Mix(fg, 0.56)
		p.Icon = bg.Mix(fg, 0.80)
		p.IconMuted = bg.Mix(fg, 0.64)
		p.Link = ResolveProseLinkColor(bg, fg, inkMuted, p.Accent, true)
		p.BubbleUserBg = bg.Mix(fg, 0.03)
		p.ComposerTray = fg.Alpha(0.05)
		p.CodeBg = bg.Mix(s.RGB(0, 0, 0), 0.18)
		p.CodeFg = fg
		p.InlineCodeBg = fg.Alpha(0.075)
		p.InlineCodeFg = bg.Mix(fg, 0.84)
		p.BackdropFrom = bg
		p.BackdropTo = bg
		return p
	}

	windowBg := bg.Mix(fg, 0.03*k*0.6)
	sidebarBase := bg.Mix(fg, 0.042*k*0.45)
	sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
	cardCol := bg.Mix(fg, 0.06*k*0.45)
	cardHoverCol := fg.Alpha(0.05)
	lineSoftCol := bg.Mix(fg, 0.05*k*1.7)
	inkMuted := bg.Mix(fg, 0.76)

	p.WindowBg = windowBg
	p.WindowTint = bg.Alpha(0.80)
	p.Shell = bg
	p.Sidebar = sidebarBase
	p.SidebarSurface = sidebarSurface
	p.Card = cardCol
	p.CardHover = cardHoverCol
	p.Elevated = fg.Alpha(0.10)
	if base.LightBg.A > 0 {
		p.Input = bg
		p.Float = bg
	}
	p.Line = bg.Mix(fg, 0.075*k*1.7)
	p.LineSoft = lineSoftCol
	p.LineFloat = fg.Alpha(0.10)
	// 仅在浅色模式本身存在自定义基底色时覆盖默认浅色设置表面，避免只改深色时误影响浅色视觉。
	if base.LightBg.A > 0 || base.LightFg.A > 0 {
		p.SettingsBg = bg
		p.SettingsNav = sidebarBase
		p.SettingsNavActive = bg
		p.SettingsNavHover = cardHoverCol
		p.SettingsCard = cardCol
		p.SettingsBorder = lineSoftCol
		p.SettingsCardBorder = lineSoftCol
	}
	p.Ink = fg
	p.InkMuted = inkMuted
	p.InkFaint = bg.Mix(fg, 0.62)
	p.Icon = bg.Mix(fg, 0.80)
	p.IconMuted = bg.Mix(fg, 0.64)
	p.Link = ResolveProseLinkColor(bg, fg, inkMuted, p.Accent, false)
	p.BubbleUserBg = fg.Alpha(0.05)
	p.ComposerTray = fg.Alpha(0.03)
	p.CodeBg = bg.Mix(s.RGB(0, 0, 0), 0.04)
	p.CodeFg = fg
	p.InlineCodeBg = fg.Alpha(0.05)
	p.InlineCodeFg = bg.Mix(fg, 0.90)
	p.BackdropFrom = bg
	p.BackdropTo = bg
	return p
}
