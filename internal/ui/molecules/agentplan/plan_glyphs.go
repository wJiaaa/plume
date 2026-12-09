// plan_glyphs.go 提供 6 态 16×16 纯 GPU 矢量状态图形绘制（含 220ms 完成对勾描边与旋转弧）、
// 默认可插拔居中旋转折叠箭头、品牌微标兜底、2px 二合一微推进弹簧进度条与 260ms 临界阻尼弹簧折叠容器。
package agentplan

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planGlyphSize         float32 = 16
	planCheckDrawDur              = 220 * time.Millisecond
	planProgressSpringDur         = 260 * time.Millisecond
	planSpinnerPeriodMs           = 1100.0
	planDecorativeFPS             = 30
)

// buildStepGlyph 在固定 16×16 槽位绘制六态专属矢量图形（不依赖单一颜色编码）：
// Done 实心绿盘白勾（完成瞬间 220ms 淡入+描边）、Active 旋转进度弧、Paused 双竖杠、
// Failed 实心红盘白感叹号、Skipped 虚线圆环、Pending 细描边空心圆环。
func buildStepGlyph(
	key string, pal ui.Reader[theme.Palette], stateFn func() StepState,
	openFn, reducedFn func() bool, labels Labels,
) ui.Element {
	initState := ui.Untrack(stateFn)
	initOpen := true
	if openFn != nil {
		initOpen = ui.Untrack(openFn)
	}
	initProg := float32(0)
	if initState == StepDone {
		initProg = 1
	}
	checkAnim := ui.NewAnimated(initProg, ui.Animation{Duration: planCheckDrawDur, Ease: theme.EasePlumeOut})

	curState := initState
	curOpen := initOpen
	curReduced := reducedFn != nil && ui.Untrack(reducedFn)

	box := ui.Box().Key(key).Style(
		s.Width(planGlyphSize), s.Height(planGlyphSize), s.Shrink(0),
	).Label(func() string {
		switch stateFn() {
		case StepFailed:
			return labels.FailedBadge
		case StepPaused:
			return labels.Pause
		case StepSkipped:
			return labels.SkippedBadge
		default:
			return ""
		}
	})

	type glyphSample struct {
		state   StepState
		open    bool
		reduced bool
	}
	ui.Watch(func() glyphSample {
		return glyphSample{
			state:   stateFn(),
			open:    openFn == nil || openFn(),
			reduced: reducedFn != nil && reducedFn(),
		}
	}, func(next, prev glyphSample) {
		curState, curOpen, curReduced = next.state, next.open, next.reduced
		if next.state == StepDone && prev.state != StepDone {
			if next.reduced {
				checkAnim.Jump(1)
			} else {
				checkAnim.Jump(0)
				checkAnim.Animate(1, ui.Animation{Duration: planCheckDrawDur, Ease: theme.EasePlumeOut})
			}
		} else if next.state != StepDone {
			checkAnim.Jump(0)
		} else if next.reduced {
			checkAnim.Jump(1)
		}
		box.Repaint()
	})
	ui.Watch(checkAnim.Get, func(_, _ float32) {
		box.Repaint()
	})
	theme.RepaintOn(box, pal)

	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur := pal.Peek()
		cx, cy := r.X+r.W*0.5, r.Y+r.H*0.5
		switch curState {
		case StepDone:
			doneDiscCol := cur.Ok.MixOklab(s.RGB(0, 0, 0), theme.Lerp(0.34, 0.22, cur.DarkMix))
			paintDoneGlyph(painter, cx, cy, doneDiscCol, cur.OnAccent, checkAnim.Peek())
		case StepActive:
			paintActiveSpinnerGlyph(painter, cx, cy, cur.Ink, !curReduced && curOpen)
		case StepPaused:
			paintPausedGlyph(painter, cx, cy, cur.InkMuted)
		case StepFailed:
			paintFailedGlyph(painter, cx, cy, cur.Danger, cur.OnAccent)
		case StepSkipped:
			paintSkippedGlyph(painter, cx, cy, cur.InkFaint)
		default:
			pendingRingCol := cur.Line.MixOklab(cur.IconMuted, 0.34)
			paintPendingGlyph(painter, cx, cy, pendingRingCol)
		}
	})
	return box
}

func paintDoneGlyph(painter *ui.Painter, cx, cy float32, discCol, checkCol s.Color, prog float32) {
	prog = min(float32(1), max(float32(0), prog))
	const rad float32 = 7.2
	discAlpha := min(float32(1), prog/0.45)
	if discAlpha > 0.01 {
		painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, discCol.Alpha(discAlpha), rad)
	}
	strokeT := min(float32(1), max(float32(0), (prog-0.16)/0.84))
	if strokeT <= 0.01 {
		return
	}
	p0x, p0y := cx-3.25, cy+0.15
	p1x, p1y := cx-0.85, cy+2.55
	p2x, p2y := cx+3.45, cy-2.35
	path := (&ui.Path{}).MoveTo(p0x, p0y).Cap(ui.RoundCap).Join(ui.RoundJoin)
	if strokeT <= 0.38 {
		k := strokeT / 0.38
		path.LineTo(theme.Lerp(p0x, p1x, k), theme.Lerp(p0y, p1y, k))
	} else {
		k := (strokeT - 0.38) / 0.62
		path.LineTo(p1x, p1y)
		path.LineTo(theme.Lerp(p1x, p2x, k), theme.Lerp(p1y, p2y, k))
	}
	painter.StrokePath(path, 1.75, checkCol)
}

func paintActiveSpinnerGlyph(painter *ui.Painter, cx, cy float32, col s.Color, animate bool) {
	const rad float32 = 6.1
	const strokeW float32 = 1.65
	painter.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col.Alpha(0.16), strokeW, rad)
	circum := float32(2 * math.Pi * float64(rad))
	arcLen := circum * 0.34
	start := float32(0.15)
	arcCol := col.Alpha(0.55)
	if animate {
		painter.AnimationFrameRate(planDecorativeFPS)
		ms := math.Mod(float64(painter.Now().UnixMilli()), planSpinnerPeriodMs)
		if ms < 0 {
			ms += planSpinnerPeriodMs
		}
		start = float32(ms / planSpinnerPeriodMs)
		arcCol = col
	}
	arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-start*circum, arcLen, circum-arcLen)
	painter.StrokePath(arc, strokeW, arcCol)
}

func paintPausedGlyph(painter *ui.Painter, cx, cy float32, col s.Color) {
	const barW, barH, gap float32 = 2.4, 8.8, 2.6
	leftX := cx - gap*0.5 - barW
	rightX := cx + gap*0.5
	topY := cy - barH*0.5
	painter.Fill(ui.Rect{X: leftX, Y: topY, W: barW, H: barH}, col, 1.1)
	painter.Fill(ui.Rect{X: rightX, Y: topY, W: barW, H: barH}, col, 1.1)
}

func paintFailedGlyph(painter *ui.Painter, cx, cy float32, discCol, markCol s.Color) {
	const rad float32 = 7.2
	painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, discCol, rad)
	stem := (&ui.Path{}).MoveTo(cx, cy-3.4).LineTo(cx, cy+0.65).Cap(ui.RoundCap)
	painter.StrokePath(stem, 1.8, markCol)
	const dotR float32 = 1.05
	painter.Fill(ui.Rect{X: cx - dotR, Y: cy + 3.05 - dotR, W: dotR * 2, H: dotR * 2}, markCol, dotR)
}

func paintSkippedGlyph(painter *ui.Painter, cx, cy float32, col s.Color) {
	const rad float32 = 6.2
	ring := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(0, 3.0, 2.55)
	painter.StrokePath(ring, 1.35, col)
}

func paintPendingGlyph(painter *ui.Painter, cx, cy float32, col s.Color) {
	const dia float32 = 13.6
	painter.Border(ui.Rect{X: cx - dia*0.5, Y: cy - dia*0.5, W: dia, H: dia}, col, 1.25, dia*0.5)
}

// defaultDropdownChevron 复用统一 L2 action.DropdownChevron 绘制围绕正中心 0°↔180° 对称旋转的折叠箭头。
func defaultDropdownChevron(key string, open *ui.Signal[bool], size float32, col func() s.Color) ui.Element {
	return action.DropdownChevron(key, open, size, col)
}

func defaultBrandMark(size float32, pal ui.Reader[theme.Palette]) {
	ui.Icon(icons.Sparkles).Style(
		s.Width(size), s.Height(size),
		s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
		s.NoShrink(true),
	)
}

// computePlanProgressFraction 计算顶部 2px 二合一进度条目标比例：
// 1. 全部完成固定 1.0；
// 2. 首步开始执行即给出清晰的微推进（≥ 8%），不再死呆在 0px 像卡死；
// 3. 当前步骤随着子活动增加与完成，在本步份额内平滑推进至至多 78%，由临界阻尼弹簧丝滑过渡。
func computePlanProgressFraction(st PlanStatus, m planMetrics) float32 {
	if m.total <= 0 {
		return 0
	}
	if st == StatusCompleted {
		return 1
	}
	base := float32(m.settled) / float32(m.total)
	if (st == StatusRunning || st == StatusPaused || st == StatusFailed) && m.settled < m.total {
		stepSlice := float32(1) / float32(m.total)
		inStep := float32(0.24)
		if m.activeSubTotal > 0 {
			startedBoost := float32(m.activeSubTotal) / (float32(m.activeSubTotal) + 3.0)
			doneRatio := float32(m.activeSubDone) / float32(m.activeSubTotal)
			inStep = 0.24 + 0.54*(0.30*startedBoost+0.70*doneRatio)
		}
		return min(float32(0.96), max(float32(0.08), base+stepSlice*inStep))
	}
	return min(float32(1), max(float32(0), base))
}

// buildHeaderProgressBar 将 Header 底分隔线升级为二合一 2px 临界阻尼弹簧进度条（260ms, Bounce: 0）。
func buildHeaderProgressBar(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], readReduced func() bool,
) {
	progSpring := ui.Animation{
		Spring:    ui.SpringOptions{Duration: planProgressSpringDur, Bounce: 0},
		NonMotion: true,
	}
	progTarget := func() float32 {
		return computePlanProgressFraction(snapMemo.Get().Status, metricsMemo.Get())
	}
	progAnim := theme.AnimateToOrJump(progTarget, progSpring, readReduced)

	curStatus := ui.Untrack(func() PlanStatus { return snapMemo.Get().Status })
	bar := ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(2), s.Shrink(0))
	ui.Watch(progAnim.Get, func(_, _ float32) { bar.Repaint() })
	ui.Watch(func() PlanStatus { return snapMemo.Get().Status }, func(st, _ PlanStatus) {
		curStatus = st
		bar.Repaint()
	})
	theme.RepaintOn(bar, pal)
	bar.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur := pal.Peek()
		painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, cur.LineSoft, 0)
		frac := min(float32(1), max(float32(0), progAnim.Peek()))
		if frac <= 0.001 || r.W <= 0 {
			return
		}
		fillCol := cur.Ink
		switch curStatus {
		case StatusCompleted:
			fillCol = cur.Ok
		case StatusFailed:
			fillCol = cur.Danger
		case StatusPaused:
			fillCol = cur.InkMuted
		}
		fillW := max(float32(4), r.W*frac)
		painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, fillCol, 1)
	})
}

func buildInlinePlanActionBtn(key string, pal ui.Reader[theme.Palette], icon *ui.SVG, label, tip string, primary bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(28), s.Padding(0, 12),
		s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
		theme.LivePressMotionState(),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if primary {
				return s.Of(
					s.Radius(cur.RSM), s.Background(cur.Ink), s.TextColor(cur.Float),
					s.Hover(s.Background(cur.Ink.Alpha(0.86))), s.Pressed(s.Background(cur.Ink.Alpha(0.76))),
					theme.HoverAttr(cur.Animating),
				)
			}
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Float), s.TextColor(cur.Ink),
				s.BorderWidth(1), s.BorderColor(cur.Line),
				s.Hover(s.Background(cur.CardHover)), s.Pressed(s.Background(cur.Elevated)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Label(label)
	if tip != "" {
		btn.Tooltip(tip)
	}
	iconCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		if primary {
			return cur.Float
		}
		return cur.InkMuted
	})
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(12.5), s.Height(12.5), s.TextColor(iconCol), s.Shrink(0))
		ui.Text(label).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func springCollapseFadeGrad(base s.Color) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 0,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.58), At: 0.52},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

// springCollapse 使用统一 260ms 临界阻尼弹簧（Bounce: 0）平滑展开/收起列表体、子活动行、历史轨迹、失败详情与 Footer，
// 收起途中阻断输入并叠加同底色柔化渐隐防文字腰斩，ReduceMotion 时单帧瞬切。
func springCollapse(key string, pal ui.Reader[theme.Palette], readOpen, reducedFn func() bool, fn func()) {
	springSpec := ui.Animation{
		Spring:    ui.SpringOptions{Duration: planProgressSpringDur, Bounce: 0},
		NonMotion: true,
	}
	grow := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 1
		}
		return 0
	}, springSpec, reducedFn)

	scopedPal, hasScoped := theme.Scoped()
	mounted := ui.NewMemo(func() bool { return readOpen() || grow.Get() > 0.005 })
	ui.Show(mounted, func() {
		clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
		var bodySize ui.Reader[ui.Size]
		clip.Children(func() {
			body := ui.Column().Key(key+"-body").Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.When(func() bool { return grow.Get() < 0.998 },
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				),
			).IgnoreInput(func() bool { return !readOpen() })
			bodySize = body.Size()
			if fn != nil {
				body.Children(func() {
					if hasScoped {
						theme.With(scopedPal, fn)
						return
					}
					fn()
				})
			}
			ui.Show(func() bool {
				g := grow.Get()
				return g > 0.02 && g < 0.99 && g*bodySize.Get().Height > 8
			}, func() {
				fadeBox := ui.Box().Key(key+"-fade").Style(
					s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(20),
					s.Height(func() s.Length { return s.Px(min(float32(20), grow.Get()*bodySize.Get().Height*0.42)) }),
				).IgnoreInput(true)
				fadeBox.Draw(func(painter *ui.Painter, r ui.Rect) {
					if bg := pal.Peek().Float; bg.A > 0 {
						painter.FillGradient(r, springCollapseFadeGrad(bg), 0)
					}
				})
				theme.RepaintOn(fadeBox, pal)
			})
		})
		clip.Style(s.Dynamic(func() s.Attr {
			g := grow.Get()
			if g >= 0.998 {
				return s.Attr{}
			}
			fade := min(float32(1), g*1.25)
			return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), g*bodySize.Get().Height)), s.Opacity(fade))
		}))
	})
}
