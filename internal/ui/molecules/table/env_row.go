// env_row.go 提供环境卡片共享的通用行原语 EnvironmentRow 与分体/整行下拉原语 EnvironmentSplitRow。
// 本文件零 *app 与业务包依赖，严格通过 theme.Palette 门面管理悬停颜色过渡与明暗连续插值。
package table

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	envRowIconBoxSize   float32 = 16
	envRowIconSVGSize   float32 = 15
	envRowDotSize       float32 = 7
	envRowDotRingWidth  float32 = 2
	envRowProgressH     float32 = 2
	envRowDisabledAlpha float32 = 0.45
	envRowBusyAlpha     float32 = 0.60
)

// EnvironmentRowSpec 描述环境卡片内标准行的图标、文本、运行绿点、底部进度条与悬停动作按钮。
type EnvironmentRowSpec struct {
	Key            string
	Icon           *ui.SVG
	IconBitmap     *ui.Bitmap
	Title          string
	Detail         string
	Fact           string
	Running        bool
	RingColor      ui.Color // 运行绿点外圈描边底色；零值时回退 p.Float
	Progress       *float32 // 0..1 行底 2px 进度细线；nil 时不绘制
	Urgent         bool     // 强调色高亮图标、fact 与进度线
	Tip            string
	OnClick        func()
	ActionLabel    string
	ActionDisabled bool
	OnAction       func()
}

// EnvironmentRow 渲染环境卡片标准行（32px 最小行高、16×16 图标列、可选运行绿点/双行说明/底部进度条与悬停动作按钮）。
func EnvironmentRow(c *ui.Context, p theme.Palette, spec EnvironmentRowSpec) ui.Element {
	stacked := spec.Detail != ""
	hasAction := spec.ActionLabel != "" && spec.OnAction != nil
	hasProgress := spec.Progress != nil
	interactive := spec.OnClick != nil || hasAction

	row := ui.Box(envKeyCtx(c, spec.Key)).FillWidth().MinHeight(theme.HeightForm).Radius(p.RBtn).Clip()
	hovered := row.Hovered() || row.FocusWithin()
	hot := interactive && hovered

	p.Hover(row.Background(envSelectColor(hot, p.CardHover, ui.Transparent)))
	titleCol := envSelectColor(hot, p.Ink, p.Ink.Alpha(0.85))
	iconCol := envSelectColor(spec.Urgent, p.Accent, envSelectColor(hot, p.InkMuted, p.InkFaint))
	factCol := envSelectColor(spec.Urgent, p.Accent, p.InkFaint)

	ringCol := spec.RingColor
	if ringCol.A == 0 {
		ringCol = p.Float
	}
	if hot {
		// 悬停态行底叠加一层前景微灰，绿点描边同步混合避免亮边割裂。
		ringCol = ringCol.Mix(p.Ink, theme.Lerp(0.05, 0.075, p.DarkMix))
	}

	padTop, padBottom := theme.Space6, theme.Space6
	if stacked {
		padTop, padBottom = 7, 7
	}
	if hasProgress {
		padBottom = theme.Space12
	}

	row.Children(func() {
		ui.Row(c).FillWidth().MinHeight(theme.HeightForm).AlignItems(ui.Center).Children(func() {
			var mainEl ui.Element
			if spec.OnClick != nil {
				mainBtn := ui.ButtonBase(c.Key("main")).Grow(1).MinWidth(0).MinHeight(theme.HeightForm).
					Radius(p.RBtn).Cursor(ui.CursorPointer).Label(spec.Title)
				p.Hover(mainBtn.Background(envSelectColor(mainBtn.Pressed(), p.Elevated, ui.Transparent)))
				mainBtn.OnClick(spec.OnClick)
				mainEl = mainBtn
			} else {
				mainEl = ui.Box(c.Key("main")).Grow(1).MinWidth(0).MinHeight(theme.HeightForm)
			}
			if spec.Tip != "" {
				mainEl.Tooltip(spec.Tip)
			}
			mainEl.Children(func() {
				align := ui.Center
				if stacked {
					align = ui.Start
				}
				ui.Row(c).FillWidth().Padding(padTop, theme.Space10, padBottom, theme.Space10).
					Gap(theme.Space10).AlignItems(align).Children(func() {
					renderEnvIcon(c, p, spec.Icon, spec.IconBitmap, iconCol, spec.Running, ringCol, stacked)
					if stacked {
						ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
							envRowTitleText(c, spec.Title, titleCol).FillWidth()
							ui.Text(c, spec.Detail).FontSize(theme.FontCaption).
								TextColor(p.InkFaint).SingleLine().Ellipsis("…").FillWidth()
						})
					} else {
						envRowTitleText(c, spec.Title, titleCol).Grow(1).MinWidth(0)
					}
				})
			})
			if !(hasAction && hovered) && spec.Fact != "" {
				ui.Box(c).Shrink(0).Padding(0, theme.Space10, 0, 0).Children(func() {
					ui.Text(c, spec.Fact).FontSize(theme.FontCaption).FontFeatures("tnum").
						TextColor(factCol).SingleLine()
				})
			}
		})
		if hasAction && hovered {
			renderEnvRowAction(c, p, spec.ActionLabel, spec.ActionDisabled, stacked, spec.OnAction)
		}
	})

	if hasProgress {
		attachEnvRowProgress(row, p, *spec.Progress, spec.Urgent)
	}
	return row
}

// EnvironmentSplitRowSpec 描述环境卡片分体操作行或整行下拉触发按钮的状态与回调。
type EnvironmentSplitRowSpec struct {
	Key          string
	Icon         *ui.SVG
	IconBitmap   *ui.Bitmap
	Title        string
	Tip          string
	AriaLabel    string
	Disabled     bool
	Busy         bool
	Working      bool
	Feedback     bool
	Open         bool
	HideMenu     bool
	MenuDisabled bool
	MenuLabel    string
	MenuTip      string
	Anchor       *ui.Handle
	OnClick      func()
	OnMenuClick  func()
	OnHover      func()
}

// EnvironmentSplitRow 渲染分体操作行或整行下拉按钮：
// 当 OnClick == nil 且 OnMenuClick != nil 时渲染整行下拉按钮；其余情况渲染左半主按钮 + 悬停/展开竖线 + 右半 32px 下拉箭头。
func EnvironmentSplitRow(c *ui.Context, p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	if spec.OnClick == nil && spec.OnMenuClick != nil {
		return renderEnvSelectRow(c, p, spec)
	}
	return renderEnvSplitButtons(c, p, spec)
}

func renderEnvSelectRow(c *ui.Context, p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	disabled := spec.Disabled || spec.MenuDisabled
	label := envFirstNonEmpty(spec.AriaLabel, spec.Title)
	btn := ui.ButtonBase(envKeyCtx(c, spec.Key)).FillWidth().MinHeight(theme.HeightForm).Radius(p.RBtn).
		Clip().Label(label).Expanded(spec.Open).Disabled(disabled).DimDisabled(false)
	if spec.Anchor != nil {
		btn.Bind(spec.Anchor)
	}
	if spec.Tip != "" {
		btn.Tooltip(spec.Tip)
	}
	if disabled {
		btn.Opacity(envRowDisabledAlpha)
	} else {
		btn.Cursor(ui.CursorPointer).OnClick(spec.OnMenuClick)
		if spec.Busy {
			btn.Opacity(envRowBusyAlpha)
		}
	}

	hovered := btn.Hovered() || btn.FocusWithin()
	trackEnvHoverEnter(btn, hovered, spec.OnHover)
	active := (!disabled && hovered) || spec.Open
	lit := active || spec.Working
	p.Hover(btn.Background(envPressOrHoverBg(p, !disabled && btn.Pressed(), lit)))
	iconCol := envSelectColor(lit, p.Ink, p.InkFaint)
	titleCol := envSelectColor(lit, p.Ink, p.Ink.Alpha(0.85))
	btn.Children(func() {
		ui.Row(c).FillWidth().MinHeight(theme.HeightForm).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).MinHeight(theme.HeightForm).
				Padding(0, theme.Space10).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
				renderEnvIconTitle(c, p, spec.Icon, spec.IconBitmap, spec.Title, iconCol, titleCol)
			})
			if !spec.HideMenu {
				renderEnvSplitSep(c, p, active)
				ui.Box(c).Size(theme.HeightForm, theme.HeightForm).Shrink(0).Center().Children(func() {
					ui.Icon(c, icons.ChevronDown).Size(envRowIconSVGSize, envRowIconSVGSize).TextColor(iconCol)
				})
			}
		})
	})
	return btn
}

func renderEnvSplitButtons(c *ui.Context, p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	row := ui.Row(envKeyCtx(c, spec.Key)).FillWidth().MinHeight(theme.HeightForm).Radius(p.RBtn).
		Clip().AlignItems(ui.Center)
	if spec.Anchor != nil {
		row.Bind(spec.Anchor)
	}
	if spec.AriaLabel != "" {
		row.Label(spec.AriaLabel)
	}
	hovered := row.Hovered() || row.FocusWithin()
	trackEnvHoverEnter(row, hovered, spec.OnHover)

	mainLocked := spec.Working || spec.Feedback
	mainDisabled := mainLocked || spec.Disabled
	showMenu := !spec.HideMenu && spec.OnMenuClick != nil
	p.Hover(row.Background(envSelectColor(spec.Open || spec.Working || hovered, p.CardHover, ui.Transparent)))
	row.Children(func() {
		mainBtn := ui.ButtonBase(c.Key("main")).Grow(1).MinWidth(0).MinHeight(theme.HeightForm).
			Padding(0, theme.Space10).Disabled(mainDisabled).DimDisabled(false)
		mainBtn.Label(envFirstNonEmpty(envIfString(!showMenu, spec.AriaLabel), spec.Title))
		if spec.Tip != "" {
			mainBtn.Tooltip(spec.Tip)
		}
		if !mainDisabled && spec.OnClick != nil {
			mainBtn.Cursor(ui.CursorPointer).OnClick(spec.OnClick)
		}
		if !mainLocked && spec.Disabled {
			mainBtn.Opacity(envRowDisabledAlpha)
		}
		mainHovered := !mainDisabled && mainBtn.Hovered()
		p.Hover(mainBtn.Background(envPressOrHoverBg(p, !mainDisabled && mainBtn.Pressed(), mainHovered)))
		lit := mainLocked || mainHovered
		iconCol := envSelectColor(lit, p.Ink, p.InkFaint)
		titleCol := envSelectColor(lit, p.Ink, p.Ink.Alpha(0.85))
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().MinHeight(theme.HeightForm).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
				renderEnvIconTitle(c, p, spec.Icon, spec.IconBitmap, spec.Title, iconCol, titleCol)
			})
		})
		if showMenu {
			renderEnvSplitSep(c, p, hovered || spec.Open)
			renderEnvSplitMenuButton(c, p, spec)
		}
	})
	return row
}

func renderEnvSplitMenuButton(c *ui.Context, p theme.Palette, spec EnvironmentSplitRowSpec) {
	menuBtn := ui.ButtonBase(c.Key("menu")).Size(theme.HeightForm, theme.HeightForm).
		Shrink(0).Center().Expanded(spec.Open).Disabled(spec.MenuDisabled).DimDisabled(false)
	if spec.MenuLabel != "" {
		menuBtn.Label(spec.MenuLabel)
	}
	if tip := envFirstNonEmpty(spec.MenuTip, spec.MenuLabel); tip != "" {
		menuBtn.Tooltip(tip)
	}
	if spec.MenuDisabled {
		menuBtn.Opacity(envRowDisabledAlpha)
	} else {
		menuBtn.Cursor(ui.CursorPointer).OnClick(spec.OnMenuClick)
	}

	menuHovered := !spec.MenuDisabled && menuBtn.Hovered()
	lit := spec.Open || menuHovered
	p.Hover(menuBtn.Background(envPressOrHoverBg(p, !spec.MenuDisabled && menuBtn.Pressed(), lit)))
	caretCol := envSelectColor(lit, p.Ink, p.InkFaint)
	menuBtn.Children(func() {
		ui.Icon(c, icons.ChevronDown).Size(envRowIconSVGSize, envRowIconSVGSize).TextColor(caretCol)
	})
}

func renderEnvIconTitle(c *ui.Context, p theme.Palette, svg *ui.SVG, bmp *ui.Bitmap, title string, iconCol, titleCol ui.Color) {
	renderEnvIcon(c, p, svg, bmp, iconCol, false, ui.Transparent, false)
	envRowTitleText(c, title, titleCol).Grow(1).MinWidth(0)
}

func envRowTitleText(c *ui.Context, title string, col ui.Color) ui.Element {
	return ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
		TextColor(col).SingleLine().Ellipsis("…")
}

func renderEnvIcon(c *ui.Context, p theme.Palette, svg *ui.SVG, bmp *ui.Bitmap, iconCol ui.Color, running bool, ringCol ui.Color, stacked bool) {
	box := ui.Box(c).Size(envRowIconBoxSize, envRowIconBoxSize).Shrink(0).Center()
	if stacked {
		box.Margin(theme.Space2, 0, 0, 0)
	}
	box.Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Size(envRowIconBoxSize, envRowIconBoxSize).Fit(ui.Contain)
		} else if svg != nil {
			ui.Icon(c, svg).Size(envRowIconSVGSize, envRowIconSVGSize).TextColor(iconCol)
		}
	})
	if running {
		dotCol := p.Ok
		box.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			dotR := ui.Rect{X: r.X + r.W - (envRowDotSize - 2), Y: r.Y + r.H - (envRowDotSize - 1), W: envRowDotSize, H: envRowDotSize}
			ringR := ui.Rect{X: dotR.X - envRowDotRingWidth, Y: dotR.Y - envRowDotRingWidth, W: dotR.W + envRowDotRingWidth*2, H: dotR.H + envRowDotRingWidth*2}
			painter.Fill(ringR, ringCol, ringR.W/2)
			painter.Fill(dotR, dotCol, dotR.W/2)
		})
	}
}

func renderEnvRowAction(c *ui.Context, p theme.Palette, label string, disabled, stacked bool, onAction func()) {
	top := float32(5)
	if stacked {
		top = theme.Space6
	}
	btn := ui.ButtonBase(c.Key("action")).Absolute().Top(top).Right(theme.Space8).
		Height(theme.HeightXS).Padding(0, theme.Space8).Radius(p.RXS).Center().
		Label(label).Disabled(disabled).DimDisabled(false)

	bg, fg := p.Elevated, p.Ink
	if disabled {
		btn.Opacity(envRowDisabledAlpha)
	} else {
		btn.Cursor(ui.CursorPointer).OnClick(onAction)
		if btn.Pressed() {
			bg, fg = p.Danger.Alpha(0.15), p.Danger
		} else if btn.Hovered() {
			fg = p.Danger
		}
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Text(c, label).FontSize(theme.FontCaption).TextColor(fg).SingleLine()
	})
}

func attachEnvRowProgress(row ui.Element, p theme.Palette, progress float32, urgent bool) {
	frac := min(float32(1), max(float32(0), progress))
	fillCol := envSelectColor(urgent, p.Accent, p.Ink.Alpha(0.26))
	trackCol := p.LineSoft
	row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		w := r.W - 36 - 10
		if w <= 0 {
			return
		}
		trackR := ui.Rect{X: r.X + 36, Y: r.Y + r.H - 5 - envRowProgressH, W: w, H: envRowProgressH}
		painter.Fill(trackR, trackCol, envRowProgressH/2)
		if frac > 0 {
			painter.Fill(ui.Rect{X: trackR.X, Y: trackR.Y, W: trackR.W * frac, H: envRowProgressH}, fillCol, envRowProgressH/2)
		}
	})
}

func renderEnvSplitSep(c *ui.Context, p theme.Palette, visible bool) {
	p.Hover(ui.Box(c).Size(1, 16).Shrink(0).Background(envSelectColor(visible, p.LineFloat, ui.Transparent)))
}

func trackEnvHoverEnter(el ui.Element, hovered bool, onHover func()) {
	if onHover == nil {
		return
	}
	prev := ui.Local(el, "env-split-hovered", func() bool { return false })
	if hovered && !*prev {
		onHover()
	}
	*prev = hovered
}

func envPressOrHoverBg(p theme.Palette, pressed, highlighted bool) ui.Color {
	if pressed {
		return p.Elevated
	}
	if highlighted {
		return p.CardHover
	}
	return ui.Transparent
}

func envSelectColor(cond bool, whenTrue, whenFalse ui.Color) ui.Color {
	if cond {
		return whenTrue
	}
	return whenFalse
}

func envFirstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func envIfString(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

func envKeyCtx(c *ui.Context, key string) *ui.Context {
	if key != "" {
		return c.Key(key)
	}
	return c
}
