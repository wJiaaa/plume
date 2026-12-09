// panel_plan_detail_primitives.go 提供统一计划右侧详情面板共享的 Satin 克制原语：
// 6 态纯 GPU 矢量状态图标、响应式语义微标与样式辅助、卡片容器、语言色文件胶囊、零 Mask 折叠块与 Markdown 块。
package plan

import (
	"math"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planDetailCollapseDur    = 220 * time.Millisecond
	planDetailSpinnerPeriod  = 1100.0
	planDetailDecorativeFPS  = 30
	planDetailMaxContentW    = float32(720)
	planDetailContentSlidePx = float32(4)
	planDetailContentFadeDur = 180 * time.Millisecond
)

type planBadgeColors struct{ fg, bg, dot s.Color }

// planReactiveColors 聚合详情视图高频响应式语义单色，消除跨文件重复 theme.ColorOf 样板。
type planReactiveColors struct {
	pal                                   ui.Reader[theme.Palette]
	ink, inkMuted, inkFaint               func() s.Color
	accent, accentDim, violet, danger, ok func() s.Color
}

func newPlanReactiveColors() planReactiveColors {
	pal := theme.Reader()
	c := func(fn func(theme.Palette) s.Color) func() s.Color { return theme.ColorOf(pal, fn) }
	return planReactiveColors{
		pal:       pal,
		ink:       c(func(p theme.Palette) s.Color { return p.Ink }),
		inkMuted:  c(func(p theme.Palette) s.Color { return p.InkMuted }),
		inkFaint:  c(func(p theme.Palette) s.Color { return p.InkFaint }),
		accent:    c(func(p theme.Palette) s.Color { return p.Accent }),
		accentDim: c(func(p theme.Palette) s.Color { return p.AccentDim }),
		violet:    c(func(p theme.Palette) s.Color { return p.Violet }),
		danger:    c(func(p theme.Palette) s.Color { return p.Danger }),
		ok:        c(func(p theme.Palette) s.Color { return p.Ok }),
	}
}

func planShellBorderStyle(pal ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(pal, func(p theme.Palette) s.Attr {
		return s.Of(s.Radius(p.RSM), s.Background(p.Shell), s.BorderColor(p.LineSoft))
	})
}
func planCardBorderStyle(pal ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(pal, func(p theme.Palette) s.Attr {
		return s.Of(s.Radius(p.RBtn), s.Background(p.Card), s.BorderColor(p.LineSoft))
	})
}
func planHoverRowStyle(pal ui.Reader[theme.Palette], radiusXS bool) s.Attr {
	return theme.StyleOf(pal, func(p theme.Palette) s.Attr {
		rad := p.RSM
		if radiusXS {
			rad = p.RXS
		}
		return s.Of(s.Radius(rad), s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating))
	})
}
func planRadiusXSStyle(pal ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(pal, func(p theme.Palette) s.Attr { return s.Radius(p.RXS) })
}

func planInkBadgeColors(p theme.Palette) planBadgeColors {
	return planBadgeColors{fg: p.Ink, bg: p.Elevated}
}
func planMutedBadgeColors(p theme.Palette) planBadgeColors {
	return planBadgeColors{fg: p.InkMuted, bg: p.Elevated}
}
func planAccentBadgeColors(p theme.Palette) planBadgeColors {
	return planBadgeColors{fg: p.Accent, bg: p.AccentDim}
}
func planVioletBadgeColors(p theme.Palette) planBadgeColors {
	return planBadgeColors{fg: p.Violet, bg: p.Violet.Alpha(0.14), dot: p.Violet}
}

func planPhaseMeta(phase corewf.PlanPhase, p theme.Palette, m locales.Messages) (string, planBadgeColors) {
	switch phase {
	case corewf.PhaseReviewing:
		return m.PlanDetailPhaseReviewing(), planVioletBadgeColors(p)
	case corewf.PhaseRunning:
		return m.PlanDetailPhaseRunning(), planBadgeColors{fg: p.Accent, bg: p.AccentDim, dot: p.Accent}
	case corewf.PhasePaused:
		return m.PlanDetailPhasePaused(), planBadgeColors{fg: p.Warning, bg: p.Warning.Alpha(0.14), dot: p.Warning}
	case corewf.PhaseDone:
		return m.PlanDetailPhaseDone(), planBadgeColors{fg: p.Ok, bg: p.Ok.Alpha(0.14), dot: p.Ok}
	default:
		return m.PlanDetailPhaseDraft(), planBadgeColors{fg: p.InkMuted, bg: p.Elevated, dot: p.InkMuted}
	}
}

func planPhaseLabel(phase corewf.PlanPhase, m locales.Messages) string {
	lbl, _ := planPhaseMeta(phase, theme.Palette{}, m)
	return lbl
}
func planPhaseColors(phase corewf.PlanPhase, p theme.Palette) planBadgeColors {
	_, cols := planPhaseMeta(phase, p, locales.Messages{})
	return cols
}
func planStepStateLabel(st corewf.TodoStatus, m locales.Messages) string {
	lbl, _ := planStepStateMeta(st, theme.Palette{}, m)
	return lbl
}
func planStepStateColors(st corewf.TodoStatus, p theme.Palette) planBadgeColors {
	_, cols := planStepStateMeta(st, p, locales.Messages{})
	return cols
}

func planStepStateMeta(st corewf.TodoStatus, p theme.Palette, m locales.Messages) (string, planBadgeColors) {
	switch st {
	case corewf.TodoStatus("paused"):
		return m.PlanNodeStatePaused(), planBadgeColors{fg: p.Warning, bg: p.Warning.Alpha(0.14), dot: p.Warning}
	case corewf.TodoInProgress:
		return m.PlanNodeStateRunning(), planBadgeColors{fg: p.Accent, bg: p.AccentDim, dot: p.Accent}
	case corewf.TodoCompleted:
		return m.PlanNodeStateDone(), planBadgeColors{fg: p.Ok, bg: p.Ok.Alpha(0.14), dot: p.Ok}
	case corewf.TodoFailed:
		return m.PlanNodeStateFailed(), planBadgeColors{fg: p.Danger, bg: p.Danger.Alpha(0.14), dot: p.Danger}
	case corewf.TodoSkipped:
		return m.PlanNodeStateSkipped(), planBadgeColors{fg: p.InkMuted, bg: p.Elevated, dot: p.InkFaint}
	default:
		return m.PlanNodeStatePending(), planBadgeColors{fg: p.InkMuted, bg: p.Elevated, dot: p.InkFaint}
	}
}

func effectiveStepStatus(phase corewf.PlanPhase, st corewf.TodoStatus) corewf.TodoStatus {
	if phase == corewf.PhasePaused && st == corewf.TodoInProgress {
		return corewf.TodoStatus("paused")
	}
	return st
}

// planStatusGlyph 绘制与中栏 Arc Agent Plan 100% 同源的 16×16 纯 GPU 矢量状态图形（响应式主题 + 状态 + 减弱动效）。
func planStatusGlyph(key string, stateFn func() corewf.TodoStatus, reducedFn func() bool) ui.Element {
	pal := theme.Reader()
	readRed := func() bool {
		return theme.ReducedOf(pal)() || (reducedFn != nil && reducedFn())
	}
	curState := ui.Untrack(stateFn)
	curReduced := ui.Untrack(readRed)
	box := ui.Box().Key(key).Style(s.Width(16), s.Height(16), s.Shrink(0))
	theme.RepaintOn(box, pal)
	type glyphKey struct {
		st  corewf.TodoStatus
		red bool
	}
	first := true
	ui.Watch(func() glyphKey {
		return glyphKey{st: stateFn(), red: readRed()}
	}, func(next, _ glyphKey) {
		curState, curReduced = next.st, next.red
		if !first {
			box.Repaint()
		}
		first = false
	})
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		curP := pal.Peek()
		paintPlanStatusGlyph(painter, r, curState, curReduced || painter.ReduceMotion(), curP)
	})
	return box
}

func planStatusGlyphStatic(key string, st corewf.TodoStatus, reducedFn func() bool) ui.Element {
	pal := theme.Reader()
	readRed := theme.ReducedOf(pal)
	box := ui.Box().Key(key).Style(s.Width(16), s.Height(16), s.Shrink(0))
	theme.RepaintOn(box, pal)
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		curP := pal.Peek()
		red := ui.Untrack(readRed) || painter.ReduceMotion() || (reducedFn != nil && ui.Untrack(reducedFn))
		paintPlanStatusGlyph(painter, r, st, red, curP)
	})
	return box
}

func paintPlanStatusGlyph(painter *ui.Painter, r ui.Rect, st corewf.TodoStatus, reduced bool, p theme.Palette) {
	doneDisc := p.Ok.MixOklab(s.RGB(0, 0, 0), theme.Lerp(0.32, 0.20, p.DarkMix))
	pendingRing := p.Line.MixOklab(p.IconMuted, 0.34)
	cx, cy := r.X+r.W*0.5, r.Y+r.H*0.5
	switch st {
	case corewf.TodoCompleted:
		const rad float32 = 7.0
		painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, doneDisc, rad)
		path := (&ui.Path{}).MoveTo(cx-3.1, cy+0.2).LineTo(cx-0.8, cy+2.5).LineTo(cx+3.3, cy-2.2).Cap(ui.RoundCap).Join(ui.RoundJoin)
		painter.StrokePath(path, 1.75, p.OnAccent)
	case corewf.TodoInProgress:
		const rad, sw float32 = 6.0, 1.65
		painter.StrokePath((&ui.Path{}).Circle(cx, cy, rad), sw, p.Ink.Alpha(0.16))
		circum := float32(2 * math.Pi * float64(rad))
		start, col := float32(0.15), p.Ink.Alpha(0.55)
		if !reduced {
			painter.AnimationFrameRate(planDetailDecorativeFPS)
			ms := math.Mod(float64(painter.Now().UnixMilli()), planDetailSpinnerPeriod)
			if ms < 0 {
				ms += planDetailSpinnerPeriod
			}
			start, col = float32(ms/planDetailSpinnerPeriod), p.Ink
		}
		painter.StrokePath((&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-start*circum, circum*0.34, circum*0.66), sw, col)
	case corewf.TodoStatus("paused"):
		const bw, bh, gap float32 = 2.3, 8.6, 2.5
		painter.Fill(ui.Rect{X: cx - gap*0.5 - bw, Y: cy - bh*0.5, W: bw, H: bh}, p.InkMuted, 1.1)
		painter.Fill(ui.Rect{X: cx + gap*0.5, Y: cy - bh*0.5, W: bw, H: bh}, p.InkMuted, 1.1)
	case corewf.TodoFailed:
		const rad, dr float32 = 7.0, 1.05
		painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, p.Danger, rad)
		painter.StrokePath((&ui.Path{}).MoveTo(cx, cy-3.2).LineTo(cx, cy+0.6).Cap(ui.RoundCap), 1.8, p.OnAccent)
		painter.Fill(ui.Rect{X: cx - dr, Y: cy + 2.95 - dr, W: dr * 2, H: dr * 2}, p.OnAccent, dr)
	case corewf.TodoSkipped:
		painter.StrokePath((&ui.Path{}).Circle(cx, cy, 6.0).Cap(ui.RoundCap).Dash(0, 3.0, 2.5), 1.35, p.InkFaint)
	default:
		const dia float32 = 13.2
		painter.Border(ui.Rect{X: cx - dia*0.5, Y: cy - dia*0.5, W: dia, H: dia}, pendingRing, 1.25, dia*0.5)
	}
}

// planPillBadge 渲染 Satin 克制圆角语义微标（hasDot 为真时展示 6px 语义彩点，零重建响应主题与语言）。
func planPillBadge(key string, textFn func() string, hasDot bool, colorFn func(theme.Palette) planBadgeColors) ui.Element {
	pal := theme.Reader()
	el := ui.Row().Style(
		s.NoShrink(true), s.Height(theme.HeightXS), s.Padding(0, theme.Space8), s.Gap(5), s.Align(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RSM), s.Background(colorFn(cur).bg)) }),
	)
	if key != "" {
		el.Key(key)
	}
	el.Children(func() {
		if hasDot {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return colorFn(cur).dot })))
		}
		ui.Text(textFn).Style(
			s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.SingleLine(true),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return colorFn(cur).fg })),
		)
	})
	return el
}

// planSectionCard 渲染无阴影、1px 细边框、圆角统一的 Satin 信息分区卡片。
func planSectionCard(key string, body func()) ui.Element {
	card := ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.BorderWidth(1), s.NoShrink(true), planCardBorderStyle(theme.Reader()))
	if key != "" {
		card.Key(key)
	}
	if body != nil {
		card.Children(body)
	}
	return card
}

// planSectionHeading 渲染分区小标题与可选右侧计数/操作插槽。
func planSectionHeading(titleFn func() string, badge string, right func()) {
	pal := theme.Reader()
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
		ui.Text(titleFn).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
		if badge != "" {
			ui.Text(badge).Style(
				s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.Padding(1, 5), s.SingleLine(true), s.NoShrink(true),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.TextColor(cur.InkFaint), s.Radius(cur.RXS), s.Background(cur.Elevated))
				}),
			)
		}
		ui.Spacer()
		if right != nil {
			right()
		}
	})
}

// planFileRow 渲染带语言扩展色图标的文件行：提供 onOpen 时可一键打开，可选尾部删除钮。
func planFileRow(key, path string, onOpen func(string), onRemove func()) {
	c := ui.Current()
	rc := newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	ext, display := strings.ToLower(filepath.Ext(path)), kit.ShortenHomePath(path)
	icoCol := theme.ColorOf(rc.pal, func(cur theme.Palette) s.Color { return theme.FileExtColor(ext, cur) })

	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.MinHeight(theme.HeightMD), s.Padding(4, 8), s.Gap(7), s.BorderWidth(1), s.Align(s.Center), planShellBorderStyle(rc.pal),
	).Children(func() {
		if onOpen != nil {
			btn := ui.ButtonBase().Key(key+"-open").Label(display).
				Tooltip(func() string { return msgsFn().PlanNodeOpenFileTip() + ": " + path }).
				Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Padding(2, 4), s.Cursor(s.CursorPointer), planHoverRowStyle(rc.pal, true))
			btn.Children(func() {
				ui.Icon(icons.FileCode).Style(s.Width(12.5), s.Height(12.5), s.TextColor(icoCol), s.NoShrink(true))
				ui.Text(display).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				ui.Icon(icons.ArrowUpRight).Style(s.Width(11), s.Height(11), s.TextColor(rc.inkFaint), s.NoShrink(true))
			})
			btn.OnClick(func() { onOpen(path) })
		} else {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Padding(2, 4)).Children(func() {
				ui.Icon(icons.FileCode).Style(s.Width(12.5), s.Height(12.5), s.TextColor(icoCol), s.NoShrink(true))
				ui.Text(display).Tooltip(path).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			})
		}
		if onRemove != nil {
			rmTip := func() string { return msgsFn().PlanNodeRemoveFileTip() }
			action.IconButton(action.IconSpec{
				Key: key + "-rm", Icon: icons.Close, LabelFunc: rmTip, TooltipFunc: rmTip,
				Size: 20, IconSize: 10.5, ShrinkZero: true, OnClick: onRemove,
			}).Style(planRadiusXSStyle(rc.pal))
		}
	})
}

// planSmoothCollapse 使用 220ms EasePlumeOut 纯高度裁切与透明度展开/收起内容（零 Element.Mask，ReduceMotion 单帧瞬切）。
func planSmoothCollapse(key string, openFn, reducedFn func() bool, surfaceBgFn func(theme.Palette) s.Color, fn func()) {
	pal := theme.Reader()
	palReduced := theme.ReducedOf(pal)
	effReduced := func() bool { return (reducedFn != nil && reducedFn()) || palReduced() }
	grow := theme.AnimateToOrJump(func() float32 {
		if openFn() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: planDetailCollapseDur, Ease: theme.EasePlumeOut, NonMotion: true}, effReduced)

	mounted := ui.NewMemo(func() bool { return openFn() || grow.Get() > 0.005 })
	ui.Show(mounted, func() {
		clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
		var bodySize ui.Reader[ui.Size]
		clip.Children(func() {
			body := ui.Column().Key(key+"-body").Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.When(func() bool { return grow.Get() < 0.998 }, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)),
			).IgnoreInput(func() bool { return !openFn() })
			bodySize = body.Size()
			if fn != nil {
				body.Children(fn)
			}
			ui.Show(func() bool {
				g := grow.Get()
				return g > 0.02 && g < 0.99 && g*bodySize.Get().Height > 8 && surfaceBgFn != nil && surfaceBgFn(pal.Get()).A > 0
			}, func() {
				fadeBox := ui.Box().Key(key+"-fade").Style(
					s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
					s.Height(func() s.Length { return s.Px(min(float32(18), grow.Get()*bodySize.Get().Height*0.42)) }),
				).IgnoreInput(true)
				theme.RepaintOn(fadeBox, pal)
				fadeBox.Draw(func(painter *ui.Painter, r ui.Rect) {
					bg := surfaceBgFn(pal.Peek())
					painter.FillGradient(r, ui.LinearGradient{
						Angle: 0,
						Stops: []ui.GradientStop{{Color: bg.Alpha(1), At: 0}, {Color: bg.Alpha(0.55), At: 0.52}, {Color: bg.Alpha(0), At: 1}},
					}, 0)
				})
			})
		})
		clip.Style(s.Dynamic(func() s.Attr {
			g := grow.Get()
			if g >= 0.998 {
				return s.Attr{}
			}
			return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), g*bodySize.Get().Height)), s.Opacity(min(float32(1), g*1.25)))
		}))
	})
}

func (a *view) buildPlanMarkdownBlock(key string, mdSig *ui.Signal[string], docDir string) {
	pal := theme.Reader()
	opts := &markdown.Options{WrapCode: true, ShareSelection: true}
	if a.host.ReplyMarkdownTheme != nil {
		opts.Theme = a.host.ReplyMarkdownTheme(pal.Peek())
	}
	if a.host.ConfigureDocumentMarkdownOptions != nil {
		a.host.ConfigureDocumentMarkdownOptions(opts, pal.Peek(), docDir, mdSig.Peek())
		firstMD := true
		ui.Watch(mdSig.Get, func(next, _ string) {
			if !firstMD {
				a.host.ConfigureDocumentMarkdownOptions(opts, pal.Peek(), docDir, next)
			}
			firstMD = false
		})
	}
	firstPal := true
	theme.WatchOn(pal, func(cur, _ theme.Palette) {
		if !firstPal {
			if a.host.ReplyMarkdownTheme != nil {
				opts.Theme = a.host.ReplyMarkdownTheme(cur)
			}
			if a.host.ConfigureDocumentMarkdownOptions != nil {
				a.host.ConfigureDocumentMarkdownOptions(opts, cur, docDir, mdSig.Peek())
			}
		}
		firstPal = false
	})
	ui.Box().Key(key+"-box").Style(s.Width(s.Fill), s.MinWidth(0)).Selectable().Children(func() {
		markdown.View(mdSig, opts).Key(key)
	})
}
