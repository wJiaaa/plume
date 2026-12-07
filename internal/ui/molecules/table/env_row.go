// env_row.go 提供环境卡片标准行原语 EnvironmentRow 及与分体行共享的 1.0 样式包与图标绘制辅助。
// 本文件零 *app 与业务包依赖，使用包级 s.Of 样式包与零绑定 s.Hover/s.GroupHover 优化高频列表行。
package table

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

var (
	envRowBaseStyle       = s.Of(s.Width(s.Fill), s.MinHeight(theme.HeightForm), s.Overflow(s.Clip))
	envSplitRowBaseStyle  = s.Of(envRowBaseStyle, s.Align(s.Center))
	envInnerRowStyle      = s.Of(s.Width(s.Fill), s.MinHeight(theme.HeightForm), s.Align(s.Center))
	envMainBaseStyle      = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(theme.HeightForm))
	envSelectMainRowStyle = s.Of(envMainBaseStyle, s.Padding(0, theme.Space10), s.Gap(theme.Space10), s.Align(s.Center))
	envSplitMainBaseStyle = s.Of(envMainBaseStyle, s.Padding(0, theme.Space10))
	envSplitMainInStyle   = s.Of(envInnerRowStyle, s.Gap(theme.Space10))
	envSplitMenuBaseStyle = s.Of(s.Width(theme.HeightForm), s.Height(theme.HeightForm), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	envIconBoxBaseStyle   = s.Of(s.Width(envRowIconBoxSize), s.Height(envRowIconBoxSize), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	envIconBoxStackStyle  = s.Of(envIconBoxBaseStyle, s.Margin(theme.Space2, 0, 0, 0))
	envIconSVGStyle       = s.Of(s.Width(envRowIconSVGSize), s.Height(envRowIconSVGSize))
	envIconBitmapStyle    = s.Of(s.Width(envRowIconBoxSize), s.Height(envRowIconBoxSize))
	envStackedColStyle    = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2))
	envTitleBaseStyle     = s.Of(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Ellipsis("…"))
	envTitleGrowStyle     = s.Of(envTitleBaseStyle, s.Grow(1), s.MinWidth(0))
	envTitleFillStyle     = s.Of(envTitleBaseStyle, s.Width(s.Fill))
	envDetailBaseStyle    = s.Of(s.FontSize(theme.FontCaption), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
	envFactWrapStyle      = s.Of(s.NoShrink(true), s.Padding(0, theme.Space10, 0, 0))
	envFactBaseStyle      = s.Of(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.SingleLine(true))
	envSplitSepBaseStyle  = s.Of(s.Width(1), s.Height(16), s.NoShrink(true))
	envActionBaseStyle    = s.Of(s.Position(s.Absolute), s.Right(theme.Space8), s.Height(theme.HeightXS), s.Padding(0, theme.Space8), s.Align(s.Center), s.Justify(s.Center))
	envActionTextStyle    = s.Of(s.FontSize(theme.FontCaption), s.SingleLine(true))
	envDisabledStyle      = s.Opacity(envRowDisabledAlpha)
	envBusyStyle          = s.Opacity(envRowBusyAlpha)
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
	RingColor      s.Color  // 运行绿点外圈描边底色；零值时回退 p.Float
	Progress       *float32 // 0..1 行底 2px 进度细线；nil 时不绘制
	Urgent         bool     // 强调色高亮图标、fact 与进度线
	Tip            string
	OnClick        func()
	ActionLabel    string
	ActionDisabled bool
	OnAction       func()
}

// EnvironmentRow 渲染环境卡片标准行（32px 最小行高、16×16 图标列、可选运行绿点/双行说明/底部进度条与悬停动作按钮）。
func EnvironmentRow(p theme.Palette, spec EnvironmentRowSpec) ui.Element {
	stacked := spec.Detail != ""
	hasAction := spec.ActionLabel != "" && spec.OnAction != nil
	hasProgress := spec.Progress != nil
	interactive := spec.OnClick != nil || hasAction
	hoverAnim := theme.HoverAttr(p.Animating)

	rowAttrs := make([]s.Attr, 0, 7)
	rowAttrs = append(rowAttrs, envRowBaseStyle, s.Radius(p.RBtn), s.Background(s.Transparent))
	if interactive {
		rowAttrs = append(rowAttrs,
			s.Hover(s.Background(p.CardHover)),
			s.FocusWithin(s.Background(p.CardHover)),
			hoverAnim,
		)
	}
	row := applyKey(ui.Box(), spec.Key).Style(rowAttrs...)
	if interactive {
		row.Group()
	}

	var rowActive *ui.Memo[bool]
	var rowHoveredSig *ui.Signal[bool]
	if hasAction {
		rowHoveredSig = ui.NewSignal(false)
		rowActive = ui.NewMemo(func() bool { return rowHoveredSig.Get() || row.FocusWithin() })
	}

	titleAttr := envInteractiveTextAttr(p.Ink.Alpha(0.85), p.Ink, interactive, true)
	iconBase := p.InkFaint
	iconHover := p.InkMuted
	if spec.Urgent {
		iconBase, iconHover = p.Accent, p.Accent
	}
	iconAttr := envInteractiveTextAttr(iconBase, iconHover, interactive && !spec.Urgent, true)
	factCol := envSelectColor(spec.Urgent, p.Accent, p.InkFaint)

	ringCol := spec.RingColor
	if !ringCol.IsSet() {
		ringCol = p.Float
	}
	hoverRingCol := ringCol.Mix(p.Ink, theme.Lerp(0.05, 0.075, p.DarkMix))
	var iconHot bool
	var iconBox ui.Element

	if hasAction || (spec.Running && interactive) {
		row.OnHover(func(in bool) {
			if rowHoveredSig != nil {
				rowHoveredSig.Set(in)
			}
			if spec.Running && interactive && iconHot != in {
				iconHot = in
				if iconBox.Valid() {
					iconBox.Repaint()
				}
			}
		})
	}

	padTop, padBottom := theme.Space6, theme.Space6
	if stacked {
		padTop, padBottom = 7, 7
	}
	if hasProgress {
		padBottom = theme.Space12
	}

	row.Children(func() {
		ui.Row().Style(envInnerRowStyle).Children(func() {
			var mainEl ui.Element
			if spec.OnClick != nil {
				mainBtn := ui.ButtonBase().Key("main").Style(
					envMainBaseStyle,
					s.Radius(p.RBtn),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Pressed(s.Background(p.Elevated)),
					hoverAnim,
				).Label(spec.Title).OnClick(spec.OnClick)
				if spec.Running {
					mainBtn.OnFocus(func(bool) {
						if iconBox.Valid() {
							iconBox.Repaint()
						}
					})
				}
				mainEl = mainBtn
			} else {
				mainEl = ui.Box().Key("main").Style(envMainBaseStyle)
			}
			if spec.Tip != "" {
				mainEl.Tooltip(spec.Tip)
			}
			mainEl.Children(func() {
				align := s.Center
				if stacked {
					align = s.Start
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(padTop, theme.Space10, padBottom, theme.Space10), s.Gap(theme.Space10), s.Align(align)).Children(func() {
					iconBox = renderEnvIcon(p, spec.Icon, spec.IconBitmap, iconAttr, spec.Running, ringCol, hoverRingCol, stacked, func() bool {
						return iconHot || (interactive && ui.Untrack(row.FocusWithin))
					})
					if stacked {
						ui.Column().Style(envStackedColStyle).Children(func() {
							ui.Text(spec.Title).Style(envTitleFillStyle, titleAttr)
							ui.Text(spec.Detail).Style(envDetailBaseStyle, s.TextColor(p.InkFaint))
						})
					} else {
						ui.Text(spec.Title).Style(envTitleGrowStyle, titleAttr)
					}
				})
			})
			if spec.Fact != "" {
				renderFact := func() {
					ui.Box().Style(envFactWrapStyle).Children(func() {
						ui.Text(spec.Fact).Style(envFactBaseStyle, s.TextColor(factCol))
					})
				}
				if hasAction {
					ui.Show(func() bool { return !rowActive.Get() }, renderFact)
				} else {
					renderFact()
				}
			}
		})
		if hasAction {
			ui.Show(rowActive, func() {
				renderEnvRowAction(p, spec.ActionLabel, spec.ActionDisabled, stacked, spec.OnAction)
			})
		}
	})

	if hasProgress {
		attachEnvRowProgress(row, p, *spec.Progress, spec.Urgent)
	}
	return row
}

func renderEnvIconTitle(p theme.Palette, svg *ui.SVG, bmp *ui.Bitmap, title string, iconAttr, titleAttr s.Attr) {
	renderEnvIcon(p, svg, bmp, iconAttr, false, s.Transparent, s.Transparent, false, nil)
	ui.Text(title).Style(envTitleGrowStyle, titleAttr)
}

func renderEnvIcon(p theme.Palette, svg *ui.SVG, bmp *ui.Bitmap, iconAttr s.Attr, running bool, ringCol, hoverRingCol s.Color, stacked bool, isHot func() bool) ui.Element {
	boxStyle := envIconBoxBaseStyle
	if stacked {
		boxStyle = envIconBoxStackStyle
	}
	box := ui.Box().Style(boxStyle)
	box.Children(func() {
		if bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(envIconBitmapStyle)
		} else if svg != nil {
			ui.Icon(svg).Style(envIconSVGStyle, iconAttr)
		}
	})
	if running {
		dotCol := p.Ok
		box.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			dotR := ui.Rect{X: r.X + r.W - (envRowDotSize - 2), Y: r.Y + r.H - (envRowDotSize - 1), W: envRowDotSize, H: envRowDotSize}
			ringR := ui.Rect{X: dotR.X - envRowDotRingWidth, Y: dotR.Y - envRowDotRingWidth, W: dotR.W + envRowDotRingWidth*2, H: dotR.H + envRowDotRingWidth*2}
			curRing := ringCol
			if isHot != nil && isHot() {
				curRing = hoverRingCol
			}
			painter.Fill(ringR, curRing, ringR.W/2)
			painter.Fill(dotR, dotCol, dotR.W/2)
		})
	}
	return box
}

func renderEnvRowAction(p theme.Palette, label string, disabled, stacked bool, onAction func()) {
	top := float32(5)
	if stacked {
		top = theme.Space6
	}
	attrs := make([]s.Attr, 0, 9)
	attrs = append(attrs,
		envActionBaseStyle, s.Top(top), s.Radius(p.RXS),
		s.Background(p.Elevated), s.TextColor(p.Ink), theme.HoverAttr(p.Animating),
	)
	if disabled {
		attrs = append(attrs, envDisabledStyle)
	} else {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.TextColor(p.Danger)),
			s.Pressed(s.Background(p.Danger.Alpha(0.15)), s.TextColor(p.Danger)),
		)
	}
	btn := ui.ButtonBase().Key("action").Style(attrs...).Label(label).Disabled(disabled).DimDisabled(false)
	if !disabled {
		btn.OnClick(onAction)
	}
	btn.Children(func() {
		ui.Text(label).Style(envActionTextStyle)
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

func envInteractiveTextAttr(base, hot s.Color, interactive, includeFocus bool) s.Attr {
	if !interactive {
		return s.TextColor(base)
	}
	if includeFocus {
		return s.Of(s.TextColor(base), s.GroupHover(s.TextColor(hot)), s.GroupFocusWithin(s.TextColor(hot)))
	}
	return s.Of(s.TextColor(base), s.GroupHover(s.TextColor(hot)))
}

func envSelectColor(cond bool, whenTrue, whenFalse s.Color) s.Color {
	if cond {
		return whenTrue
	}
	return whenFalse
}
