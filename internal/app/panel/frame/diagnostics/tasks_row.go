// tasks_row.go 是「后台任务」面板里一行的共用结构：任务、子智能体、终端都是这一套。一组里的行合在一个只描一像素边的面板里，
// 中间用细分隔线隔开，不填底色、不加阴影；行首的图标槽在运行时画设置里选的运行指示，结束时缩放淡换成对勾（描一次）或叉；
// 收起时标题下是最新一行输出，换行时旧的一行往上淡出、新的从下方淡入；展开收起原地走不回弹的弹簧，箭头跟着转。
// 悬停时整行轻微高亮，复制这类次要操作悬停或键盘聚焦时才出现。开了「减少动效」就都直接切换，字不丢。
package diagnostics

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// 行首图标槽里的几种图标。
const (
	glyphRun    = "run"    // 在跑：设置里选的呼吸或转圈
	glyphOK     = "ok"     // 顺利结束：对勾，从运行指示换过来时描一次
	glyphFail   = "fail"   // 出错或非零退出：叉
	glyphStop   = "stop"   // 被停下
	glyphQueued = "queued" // 子智能体还在排队
	glyphTerm   = "term"   // 前台没有进程在跑的终端
)

const (
	// rowIndent 是标题左缘到行左缘的距离（左边距 10 + 图标槽 14 + 间距 8），标题下的几行都从这里起。
	rowIndent float32 = 32
	// justFinishedHold 是任务在面板里看着结束后，留在「运行中」的时长：运行指示收成对勾或叉，停一下再挪到「已结束」，
	// 和工具行跑完后对勾停留的时长一样。
	justFinishedHold = 1800 * time.Millisecond
	// latestLineExitDur、latestLineEnterDur 是最新一行换行时旧行往上淡出、新行从下方淡入的时长；latestLineShift 是移动的距离。
	latestLineExitDur  = 100 * time.Millisecond
	latestLineEnterDur = 160 * time.Millisecond
	latestLineShift    = 3
	// revealDur 是次要操作悬停时淡入淡出的时长。
	revealDur = 120 * time.Millisecond
)

// taskRowSpec 描述面板里的一行。
type taskRowSpec struct {
	Key string
	// First 为真时是这一组里的第一行，顶上不画分隔线。
	First   func() bool
	Glyph   func() string
	Title   func() string
	Tooltip func() string
	// Ended 为真时标题用弱一点的颜色。
	Ended func() bool
	// Label 是标题后弱色的来源（「拍档 · 项目」）；为 nil 时不画。
	Label func() string
	// Badge 画在标题后，如「监视」标记。
	Badge func()
	// Meta 是右侧读数（计时、结果），Actions 是右侧常显的操作（停止）。
	Meta    func()
	Actions func()
	// Expanded 为 nil 表示这一行点了去别处（子智能体打开它的会话），箭头朝右不转。
	Expanded func() bool
	OnToggle func()
	// Highlight 为真时整行淡淡地染一层强调色（从别处定位过来）。
	Highlight func() bool
	// Sub 是标题下常驻的几行（最新一行输出、端口、错误）。
	Sub func()
	// Body 是展开后的内容，画在一条细分隔线下。
	Body    func()
	Reduced func() bool
}

// buildTaskRow 画一行。行头整条都能点着展开收起：标题那块是给读屏和键盘用的按钮，计时、箭头和空白处也跟着它走；
// 右侧的停止按钮自己接点击，不会顺带展开。
func buildTaskRow(spec taskRowSpec, host TasksHost, ic Icons) ui.Element {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	row := ui.Column().Key(spec.Key).Group().Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			if spec.First == nil || spec.First() {
				return s.BorderWidth(0)
			}
			return s.BorderWidth(1, 0, 0, 0)
		}),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg, hover := s.Transparent, cur.CardHover
			if spec.Highlight != nil && spec.Highlight() {
				bg, hover = cur.AccentDim, cur.AccentDim
			}
			return s.Of(s.BorderColor(cur.LineSoft), s.Background(bg), s.Hover(s.Background(hover)), theme.HoverAttr(cur.Animating))
		}),
	)
	row.Children(func() {
		head := ui.Row().Key(spec.Key+"-head").Style(
			s.Width(s.Fill), s.Padding(theme.Space4, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
		)
		if spec.OnToggle != nil {
			head.OnClick(spec.OnToggle)
		}
		head.Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:         spec.Key + "-toggle",
				Label:       spec.Title,
				Tooltip:     spec.Tooltip,
				Tone:        primitive.ToneBare,
				Radius:      primitive.RadiusSM,
				MinHeight:   theme.HeightForm,
				Expanded:    spec.Expanded,
				HasExpanded: spec.Expanded != nil,
				ExtraStyle:  []s.Attr{s.Grow(1), s.MinWidth(0)},
				OnClick:     spec.OnToggle,
				Children: func(primitive.InteractiveState) {
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
						buildTaskGlyph(spec.Key+"-glyph", spec.Glyph, host, ic, spec.Reduced)
						ui.Text(spec.Title).Style(
							s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
							s.TextColor(func() s.Color {
								cur := pal.Get()
								if spec.Ended != nil && spec.Ended() {
									return cur.InkMuted
								}
								return cur.Ink
							}),
							s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
						)
						if spec.Badge != nil {
							spec.Badge()
						}
						if spec.Label != nil {
							ui.Text(spec.Label).Style(
								s.FontSize(theme.FontCaption), s.TextColor(inkFaint),
								s.MaxWidth(s.Percent(40)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(0),
							)
						}
					})
				},
			})
			if spec.Meta != nil {
				spec.Meta()
			}
			if spec.Actions != nil {
				spec.Actions()
			}
			if spec.Expanded != nil {
				anim.RotatingChevron(spec.Expanded, 12, inkFaint, 0, rowReduced(spec.Reduced))
			} else {
				ui.Icon(ic.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
			}
		})
		if spec.Sub != nil {
			spec.Sub()
		}
		if spec.Body != nil && spec.Expanded != nil {
			display.CollapseSpring(spec.Key+"-body", spec.Expanded, spec.Reduced, func() {
				ui.Column().Key(spec.Key+"-body-in").Style(
					s.Width(s.Fill), s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				).Children(spec.Body)
			})
		}
	})
	return row
}

func rowReduced(reduced func() bool) bool {
	return reduced != nil && ui.Untrack(reduced)
}

// buildTaskGlyph 画行首 14×14 的图标槽。图标换了就缩放淡换（anim.GlyphSlot），旁边的字不挪；行刚画出来时直接是当时的图标，
// 列表从别处挪过来、重建时不闪对勾。
func buildTaskGlyph(key string, read func() string, host TasksHost, ic Icons, reduced func() bool) {
	pal := theme.Reader()
	tone := func(pick func(theme.Palette) s.Color) func() s.Color { return theme.ColorOf(pal, pick) }
	icon := func(svg *ui.SVG, size float32, col func() s.Color) {
		ui.Icon(svg).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
	}
	anim.GlyphSlot(key, 14, read, reduced, func(k string, entering bool) {
		box := ui.Box().Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center))
		if tip := glyphTip(k); tip != nil {
			box.Label(tip).Tooltip(tip)
		}
		box.Children(func() {
			switch k {
			case glyphRun:
				drawRunningIndicator(host, pal, reduced)
			case glyphOK:
				anim.DrawCheck(13, tone(func(cur theme.Palette) s.Color { return cur.Ok }), entering, rowReduced(reduced))
			case glyphFail:
				icon(icons.XCircle, 13, tone(func(cur theme.Palette) s.Color { return cur.Danger }))
			case glyphStop:
				icon(icons.CircleStop, 13, tone(func(cur theme.Palette) s.Color { return cur.InkFaint }))
			case glyphQueued:
				icon(icons.CircleDashed, 13, tone(func(cur theme.Palette) s.Color { return cur.InkFaint }))
			case glyphTerm:
				icon(ic.Terminal, 12, tone(func(cur theme.Palette) s.Color { return cur.InkFaint }))
			}
		})
	})
}

// glyphTip 是图标的读屏名和悬停提示；空闲终端的图标只是装饰，不读。
func glyphTip(k string) func() string {
	switch k {
	case glyphRun:
		return locales.DiagJobRunning
	case glyphOK:
		return locales.DiagJobDone
	case glyphFail:
		return locales.DiagJobFailed
	case glyphStop:
		return locales.DiagJobStopped
	case glyphQueued:
		return locales.DiagQueued
	}
	return nil
}

// drawRunningIndicator 画运行指示，和侧栏、对话里的一样跟着设置里选的样式走（转圈或呼吸），改了设置就地换。
func drawRunningIndicator(host TasksHost, pal ui.Reader[theme.Palette], reduced func() bool) {
	accent := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })
	violet := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Violet })
	ui.DynamicOn(host.runningStyle, func(style string) {
		if style == "spinner" {
			anim.DrawActionSpinner(12, accent, rowReduced(reduced))
			return
		}
		anim.DrawPlumeBreathe(12, accent, violet, rowReduced(reduced))
	})
}

// buildLatestLine 在标题下写最新一行输出（弱色、一行截断）。seq 变了才做换行动画：旧行冻结在原来的字上往上淡出，
// 等它走完新行再从下方淡入，两行不叠在一处；seq 没变时字直接换。刚画出来的第一行不淡入（它跟着这一行展开出现），
// 减少动效时不做动画。
func buildLatestLine(key string, line func() string, seq func() uint64, reduced func() bool) {
	pal := theme.Reader()
	c := ui.Current()
	h := anim.OpticalSingleLineBoxHeight(c, theme.FontCaption, "Ag")
	margin := anim.OpticalSingleLineMarginAttr(c, theme.FontCaption)
	mounted := false
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(h), s.Overflow(s.Clip)).Children(func() {
		ui.DynamicOn(seq, func(own uint64) {
			entering := mounted
			mounted = true
			frozen := ui.Untrack(line)
			text := func() string {
				if seq() == own {
					frozen = line()
				}
				return frozen
			}
			ui.Text(text).Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
				s.FontSize(theme.FontCaption), margin,
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true), s.Ellipsis("…"),
				latestLineSwapAttr(rowReduced(reduced), entering),
			)
		})
	})
}

// latestLineSwapAttr 是最新一行的进出场：出场往上 3 像素淡出 100ms；入场（enter 为真时）等旁边出场的走完，再从下方 3 像素
// 淡入 160ms。
func latestLineSwapAttr(reduced, enter bool) s.Attr {
	if reduced {
		return ui.Animate(nil)
	}
	return theme.MotionAttr(motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: latestLineEnterDur, Ease: theme.EasePlumeOut},
			Opacity:   true, Pose: true, AfterExits: true,
			ExitDuration: latestLineExitDur, ExitEase: motion.EaseIn,
		},
		Enter: s.Of(s.Y(latestLineShift), s.Opacity(0)), Exit: s.Of(s.Y(-latestLineShift), s.Opacity(0)),
		HasEnter: enter, HasExit: true,
	})
}

// revealOnRowHover 是次要操作的样式：平时透明，整行悬停或行里有键盘焦点时淡入。透明时仍在原处占位，
// 指针要点到它必先停在这一行上，所以它出现在先、点击在后。
func revealOnRowHover(reduced bool) s.Attr {
	attrs := []s.Attr{s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1))}
	if !reduced {
		attrs = append(attrs, theme.MotionAttr(motion.Spec{
			Transition: ui.Transition{Animation: ui.Animation{Duration: revealDur, Ease: motion.EaseOut}, Opacity: true},
		}))
	}
	return s.Of(attrs...)
}

// buildRowGroupPanel 把一组行合在一个只描一像素边的面板里：不填底色、不加阴影，行和行之间是细分隔线。
func buildRowGroupPanel(key string, body func()) {
	pal := theme.Reader()
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RCard), s.BorderColor(cur.LineSoft)) }),
	).Children(body)
}
