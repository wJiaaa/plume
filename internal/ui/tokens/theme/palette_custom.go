// palette_custom.go 提供可选自定义浅/深背景与前景色（BaseColors）的色板派生与 Oklab 平滑插值支持。
package theme

import "github.com/egoist/mygo/ui"

// BaseColors 描述用户在外观页自定义的浅色/深色背景与前景色；Alpha==0 的通道自动回退 Plume 出厂基底色。
type BaseColors struct {
	LightBg ui.Color
	LightFg ui.Color
	DarkBg  ui.Color
	DarkFg  ui.Color
}

// HasCustom 报告是否存在任一非零自定义基底色。
func (b BaseColors) HasCustom() bool {
	return b.LightBg.A > 0 || b.LightFg.A > 0 || b.DarkBg.A > 0 || b.DarkFg.A > 0
}

// ResolvePair 返回指定明暗模式下的最终基底背景色与前景色。
func (b BaseColors) ResolvePair(dark bool) (bg, fg ui.Color) {
	if dark {
		bg = ui.Hex("#191919")
		fg = ui.Hex("#eeeeee")
		if b.DarkBg.A > 0 {
			bg = b.DarkBg
		}
		if b.DarkFg.A > 0 {
			fg = b.DarkFg
		}
		return bg, fg
	}
	bg = ui.Hex("#ffffff")
	fg = ui.Hex("#262626")
	if b.LightBg.A > 0 {
		bg = b.LightBg
	}
	if b.LightFg.A > 0 {
		fg = b.LightFg
	}
	return bg, fg
}

// ComputeWithColors 在可选自定义浅/深基底色之上计算完整语义色板；base 全零时结果与 Compute 完全一致。
func ComputeWithColors(dark bool, accent ui.Color, contrast float64, base BaseColors) Palette {
	if !base.HasCustom() {
		return Compute(dark, accent, contrast)
	}
	if accent.A == 0 {
		accent = ui.Hex("#339cff")
	}
	rXS, rSM, rBtn, rCard, rDialog := ComputeRadii()
	k := float32(0.5 + contrast)
	bg, fg := base.ResolvePair(dark)
	if dark {
		windowBg := bg.Mix(ui.RGB(0, 0, 0), 0.20)
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		floatCol := bg.Mix(fg, 0.10*k)
		return Palette{
			Dark:            true,
			DarkMix:         1,
			HasCustomColors: true,
			WindowBg:        windowBg,
			WindowTint:      windowBg.Alpha(0.76),
			Shell:           bg,
			Sidebar:         sidebarBase,
			SidebarSurface:  sidebarSurface,
			Card:            bg.Mix(fg, 0.03),
			CardHover:       fg.Alpha(0.075),
			Elevated:        fg.Alpha(0.15),
			Input:           bg.Mix(fg, 0.035*k),
			Float:           floatCol,
			Line:            bg.Mix(fg, 0.075*k),
			LineSoft:        bg.Mix(fg, 0.05*k),
			LineFloat:       fg.Alpha(0.10),
			Ink:             fg,
			InkMuted:        bg.Mix(fg, 0.72),
			InkFaint:        bg.Mix(fg, 0.56),
			Icon:            bg.Mix(fg, 0.80),
			IconMuted:       bg.Mix(fg, 0.64),
			Accent:          accent,
			AccentDim:       accent.Alpha(0.14),
			OnAccent:        ui.Hex("#ffffff"),
			Violet:          ui.Hex("#b18cf5"),
			Ok:              ui.Hex("#3ecf8e"),
			Warning:         ui.Hex("#fbbf24"),
			Danger:          ui.Hex("#f2555a"),
			BubbleUserBg:    bg.Mix(fg, 0.03),
			ComposerTray:    fg.Alpha(0.05),
			CodeBg:          bg.Mix(ui.RGB(0, 0, 0), 0.18),
			CodeFg:          fg,
			InlineCodeBg:    fg.Alpha(0.10),
			InlineCodeFg:    fg,
			BackdropFrom:    bg,
			BackdropTo:      bg,
			RXS:             rXS,
			RSM:             rSM,
			RBtn:            rBtn,
			RCard:           rCard,
			RDialog:         rDialog,
			RBubble:         20,
			RPill:           999,
		}
	}

	windowBg := bg.Mix(fg, 0.03*k*0.6)
	sidebarBase := bg.Mix(fg, 0.042*k*0.45)
	sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
	inputBg := bg
	floatBg := bg
	if base.LightBg.A == 0 {
		inputBg = ui.Hex("#ffffff")
		floatBg = ui.Hex("#ffffff")
	}
	return Palette{
		Dark:            false,
		DarkMix:         0,
		HasCustomColors: true,
		WindowBg:        windowBg,
		WindowTint:      bg.Alpha(0.80),
		Shell:           bg,
		Sidebar:         sidebarBase,
		SidebarSurface:  sidebarSurface,
		Card:            bg.Mix(fg, 0.06*k*0.45),
		CardHover:       fg.Alpha(0.05),
		Elevated:        fg.Alpha(0.10),
		Input:           inputBg,
		Float:           floatBg,
		Line:            bg.Mix(fg, 0.075*k*1.7),
		LineSoft:        bg.Mix(fg, 0.05*k*1.7),
		LineFloat:       fg.Alpha(0.10),
		Ink:             fg,
		InkMuted:        bg.Mix(fg, 0.72),
		InkFaint:        bg.Mix(fg, 0.54),
		Icon:            bg.Mix(fg, 0.80),
		IconMuted:       bg.Mix(fg, 0.64),
		Accent:          accent,
		AccentDim:       accent.Alpha(0.10),
		OnAccent:        ui.Hex("#ffffff"),
		Violet:          ui.Hex("#b18cf5"),
		Ok:              ui.Hex("#3ecf8e"),
		Warning:         ui.Hex("#d97706"),
		Danger:          ui.Hex("#c92a30"),
		BubbleUserBg:    fg.Alpha(0.05),
		ComposerTray:    fg.Alpha(0.03),
		CodeBg:          bg.Mix(ui.RGB(0, 0, 0), 0.04),
		CodeFg:          fg,
		InlineCodeBg:    fg.Alpha(0.075),
		InlineCodeFg:    fg,
		BackdropFrom:    bg,
		BackdropTo:      bg,
		RXS:             rXS,
		RSM:             rSM,
		RBtn:            rBtn,
		RCard:           rCard,
		RDialog:         rDialog,
		RBubble:         20,
		RPill:           999,
	}
}
