// skin.go 提供宿主通用的声明式皮肤覆写契约（SkinOverride）、色板合成、外圈渐变绘制与平滑换肤过渡。
// 本文件仅依赖 mygo/ui 与 satin-mygo/motion，零业务依赖，可供内置换肤工坊与未来外部插件共用。
package theme

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// SkinOverride 描述一套皮肤对 Plume 全站语义色板、圆角与窗口外圈渐变的覆写项。
// 未提供的可选通道保持 zero 值（Alpha==0），由底层默认色板承接。
type SkinOverride struct {
	Key            string
	Dark           bool
	HasBackdrop    bool
	BackdropFrom   ui.Color
	BackdropTo     ui.Color
	WindowBg       ui.Color
	WindowTint     ui.Color
	Shell          ui.Color
	Sidebar        ui.Color
	SidebarSurface ui.Color
	Card           ui.Color
	CardHover      ui.Color
	Elevated       ui.Color
	Input          ui.Color
	Float          ui.Color
	Line           ui.Color
	LineSoft       ui.Color
	LineFloat      ui.Color
	Ink            ui.Color
	InkMuted       ui.Color
	InkFaint       ui.Color
	Accent         ui.Color
	AccentDim      ui.Color
	OnAccent       ui.Color
	Violet         ui.Color
	Ok             ui.Color
	Warning        ui.Color
	Danger         ui.Color
	CodeBg         ui.Color
	CodeFg         ui.Color
	InlineCodeBg   ui.Color
	InlineCodeFg   ui.Color
	HasRadiusBtn   bool
	RadiusBtn      float32
	HasRadiusCard  bool
	RadiusCard     float32
}

func pickColor(override, fallback ui.Color) ui.Color {
	if override.A > 0 {
		return override
	}
	return fallback
}

// ApplySkin 将 SkinOverride 叠加到基础色板上，产出可直接渲染的稳态 Palette。
func ApplySkin(base Palette, skin SkinOverride) Palette {
	out := base
	out.Dark = skin.Dark
	if skin.Dark {
		out.DarkMix = 1
	} else {
		out.DarkMix = 0
	}
	out.HasSkin = true

	out.WindowBg = pickColor(skin.WindowBg, out.WindowBg)
	out.WindowTint = pickColor(skin.WindowTint, out.WindowBg)
	out.Shell = pickColor(skin.Shell, out.Shell)
	out.Sidebar = pickColor(skin.Sidebar, out.Sidebar)
	if skin.SidebarSurface.A > 0 {
		out.SidebarSurface = skin.SidebarSurface
	} else {
		// 对齐旧版停靠侧栏与主区 6:4 OKLab 混合层次。
		out.SidebarSurface = out.Shell.MixOklab(out.Sidebar, 0.40)
	}
	out.Card = pickColor(skin.Card, out.Card)
	out.CardHover = pickColor(skin.CardHover, out.CardHover)
	out.Elevated = pickColor(skin.Elevated, out.Elevated)
	out.Input = pickColor(skin.Input, out.Input)
	out.Float = pickColor(skin.Float, out.Float)
	out.Line = pickColor(skin.Line, out.Line)
	out.LineSoft = pickColor(skin.LineSoft, out.Line)
	out.LineFloat = pickColor(skin.LineFloat, out.Ink.Alpha(0.12))
	out.Ink = pickColor(skin.Ink, out.Ink)
	out.InkMuted = pickColor(skin.InkMuted, out.InkMuted)
	out.InkFaint = pickColor(skin.InkFaint, out.InkFaint)
	out.Icon = out.Shell.Mix(out.Ink, 0.80)
	out.IconMuted = out.Shell.Mix(out.Ink, 0.64)
	out.Accent = pickColor(skin.Accent, out.Accent)
	out.AccentDim = pickColor(skin.AccentDim, out.AccentDim)
	out.OnAccent = pickColor(skin.OnAccent, out.OnAccent)
	out.Violet = pickColor(skin.Violet, out.Violet)
	out.Ok = pickColor(skin.Ok, out.Ok)
	out.Warning = pickColor(skin.Warning, out.Warning)
	out.Danger = pickColor(skin.Danger, out.Danger)

	// 若未显式覆写 LineFloat，按皮肤新 Ink 推导半透明描边以适配外圈底纹。
	if skin.LineFloat.A == 0 {
		out.LineFloat = out.Ink.Alpha(0.12)
	}
	// 用户气泡与输入框托盘随皮肤前景/主背景自然协调。
	if skin.Dark {
		out.BubbleUserBg = out.Shell.Mix(out.Ink, 0.05)
		out.ComposerTray = out.Ink.Alpha(0.06)
	} else {
		out.BubbleUserBg = out.Ink.Alpha(0.05)
		out.ComposerTray = out.Ink.Alpha(0.04)
	}

	out.CodeBg = pickColor(skin.CodeBg, out.Shell.Mix(ui.RGB(0, 0, 0), Lerp(0.04, 0.16, out.DarkMix)))
	out.CodeFg = pickColor(skin.CodeFg, out.Ink)
	out.InlineCodeBg = pickColor(skin.InlineCodeBg, out.Ink.Alpha(Lerp(0.075, 0.10, out.DarkMix)))
	out.InlineCodeFg = pickColor(skin.InlineCodeFg, out.Ink)

	if skin.HasBackdrop {
		out.BackdropFrom = skin.BackdropFrom
		out.BackdropTo = skin.BackdropTo
		out.BackdropAlpha = 1
	} else {
		out.BackdropFrom = out.WindowBg
		out.BackdropTo = out.WindowBg
		out.BackdropAlpha = 0
	}

	if skin.HasRadiusBtn {
		out.RBtn = skin.RadiusBtn
		out.RSM = max(float32(2), skin.RadiusBtn*0.75)
		out.RXS = max(float32(2), skin.RadiusBtn*0.5)
	}
	if skin.HasRadiusCard {
		out.RCard = skin.RadiusCard
		out.RDialog = max(skin.RadiusCard*1.35, skin.RadiusCard+6)
		out.RBubble = max(skin.RadiusCard+4, 18)
	}
	if out.RPill <= 0 {
		out.RPill = 999
	}
	if out.RBubble <= 0 {
		out.RBubble = 20
	}
	return out
}

// DrawWindowBackdrop 在存在外圈渐变底纹（BackdropAlpha > 0）时于窗口根层绘制 160° Oklab 线性渐变。
func (p Palette) DrawWindowBackdrop(painter *ui.Painter, r ui.Rect) {
	if p.BackdropAlpha <= SnapEpsilon {
		return
	}
	painter.FillGradient(r, ui.LinearGradient{
		From:  p.BackdropFrom.Alpha(p.BackdropAlpha),
		To:    p.BackdropTo.Alpha(p.BackdropAlpha),
		Angle: 160,
		Oklab: true,
	}, 0)
}

type skinThemeKey struct {
	isSkin   bool
	skinKey  string
	dark     bool
	accent   ui.Color
	contrast int32
	base     BaseColors
}

func defaultThemeKey(dark bool, accent ui.Color, contrast float64, base BaseColors) skinThemeKey {
	return skinThemeKey{
		dark:     dark,
		accent:   accent,
		contrast: int32(math.Round(contrast * 1000)),
		base:     base,
	}
}

type skinTrack struct {
	initialized bool
	hasActive   bool
	lastKey     skinThemeKey
	from        Palette
	to          Palette
	shown       Palette
	wasMoving   bool
	epoch       uint64
}

// ResolveWithSkin 在原有 Resolve 的基础上增加完整皮肤覆写与全色板 Oklab 平滑过渡。
func ResolveWithSkin(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, skin *SkinOverride, reduced bool) Palette {
	return ResolveWithSkinAndColors(c, targetDark, targetAccent, targetContrast, BaseColors{}, skin, reduced)
}

// ResolveWithSkinAndColors 同时支持换肤工坊皮肤覆写与用户自定义浅/深基底色。
func ResolveWithSkinAndColors(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, base BaseColors, skin *SkinOverride, reduced bool) Palette {
	if targetAccent.A == 0 {
		targetAccent = ui.Hex("#339cff")
	}
	root := c.Root()
	st := ui.Local(root, "plume-theme-skin-track", func() skinTrack { return skinTrack{} })

	if skin == nil && !st.hasActive {
		p := ResolveWithColors(c, targetDark, targetAccent, targetContrast, base, reduced)
		st.initialized = true
		st.shown = p
		st.from = p
		st.to = p
		st.lastKey = defaultThemeKey(targetDark, targetAccent, targetContrast, base)
		p.Epoch += st.epoch
		return p
	}

	st.hasActive = true
	var targetKey skinThemeKey
	var skinBaseAccent ui.Color
	if skin != nil {
		skinBaseAccent = skin.Accent
		if skinBaseAccent.A == 0 {
			skinBaseAccent = targetAccent
		}
		targetKey = skinThemeKey{
			isSkin:   true,
			skinKey:  skin.Key,
			dark:     skin.Dark,
			accent:   skinBaseAccent,
			contrast: int32(math.Round(targetContrast * 1000)),
		}
	} else {
		targetKey = defaultThemeKey(targetDark, targetAccent, targetContrast, base)
	}
	targetPalette := st.to
	if !st.initialized || targetKey != st.lastKey {
		if skin != nil {
			targetPalette = ApplySkin(Compute(skin.Dark, skinBaseAccent, targetContrast), *skin)
		} else {
			targetPalette = ComputeWithColors(targetDark, targetAccent, targetContrast, base)
		}
	}

	moving := false
	if !st.initialized || reduced {
		if st.initialized && st.lastKey != targetKey {
			st.epoch++
		}
		st.initialized = true
		st.lastKey = targetKey
		st.from = targetPalette
		st.to = targetPalette
		st.shown = targetPalette
		root.Jump("plume-theme-skin-k", 1)
	} else {
		if targetKey != st.lastKey {
			st.from = st.shown
			st.to = targetPalette
			st.lastKey = targetKey
			root.Jump("plume-theme-skin-k", 0)
		}
		k := root.AnimateTo("plume-theme-skin-k", 1, ui.Animation{
			Duration:  DarkDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
		if k >= 1-SnapEpsilon {
			st.from = st.to
			st.shown = st.to
		} else {
			st.shown = Mix(st.from, st.to, max(0, k))
			moving = true
		}
	}

	if st.wasMoving && !moving {
		st.epoch++
	}
	st.wasMoving = moving

	// 撤下皮肤并收敛至稳态默认外观时，同步底层明暗/对比度/强调色/自定义基底色轨道并交回原 Resolve 路径。
	if skin == nil && !moving {
		st.hasActive = false
		syncDefaultTracks(root, targetDark, targetAccent, targetContrast, base)
	}

	out := st.shown
	out.Animating = moving
	out.Reduced = reduced
	out.Epoch = st.epoch
	return out
}

func syncDefaultTracks(root ui.Element, dark bool, accent ui.Color, contrast float64, base BaseColors) {
	wantDark := float32(0)
	if dark {
		wantDark = 1
	}
	root.Jump("plume-theme-dark", wantDark)
	root.Jump("plume-theme-contrast", float32(contrast))
	accTrack := ui.Local(root, "plume-theme-accent-track", func() accentTrack { return accentTrack{} })
	accTrack.initialized = true
	accTrack.from = accent
	accTrack.to = accent
	accTrack.shown = accent
	root.Jump("plume-theme-accent-k", 1)
	baseTrack := ui.Local(root, "plume-theme-base-track", func() baseColorsTrack { return baseColorsTrack{} })
	baseTrack.initialized = true
	baseTrack.from = base
	baseTrack.to = base
	baseTrack.shown = base
	root.Jump("plume-theme-base-k", 1)
}
