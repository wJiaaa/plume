// plan_substeps.go 实现步骤下方的全量多行执行细节轨迹流：
// 语义图标映射（文件/编辑/新建/搜索/终端/测试/子智能体/浏览/错误）、状态着色、
// 新到达 Substep 260ms 临界阻尼弹簧纯 GPU 滑入（无 Scale 无 Mask）与超多条数轻量展开切换。
package agentplan

import (
	"fmt"
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// defaultVisibleSubsteps 克制展示单步骤最新 3 条执行记录，超出时通过轻量按钮按需展开或于右侧详情查看，防止撑爆滚区裁切步骤标题。
	defaultVisibleSubsteps = 3
	substepEnterOffsetY    = float32(6)
	substepPulsePeriodMs   = 1500.0
)

func substepStableKey(idx int, sub Substep) string {
	if sub.ID != "" {
		return sub.ID
	}
	return fmt.Sprintf("i:%d:%d:%s", idx, sub.Kind, sub.Text)
}

func substepIcon(kind SubstepKind, st SubstepState) *ui.SVG {
	if st == SubstepFailed {
		return icons.CircleAlert
	}
	switch kind {
	case SubstepRead:
		return icons.FileText
	case SubstepCreate:
		return icons.FilePlus
	case SubstepEdit:
		return icons.Pencil
	case SubstepSearch:
		return icons.Search
	case SubstepRun:
		return icons.SquareTerminal
	case SubstepTest:
		return icons.FlaskConical
	case SubstepAgent:
		return icons.Bot
	case SubstepWeb:
		return icons.Globe
	default:
		return icons.Wrench
	}
}

func buildSubstepsBlock(
	rowKey string,
	pal ui.Reader[theme.Palette],
	subsMemo *ui.Memo[[]Substep],
	stepStateMemo *ui.Memo[StepState],
	readReduced func() bool,
	labels labelSource,
) {
	showAllSig := ui.NewSignal(false)

	// 挂载首帧记录已存在的子活动键，仅对执行中后续新到达的 Substep 触发 260ms 临界阻尼滑入。
	initSubs := ui.Untrack(subsMemo.Get)
	initialKeys := make(map[string]bool, len(initSubs))
	for i, sub := range initSubs {
		initialKeys[substepStableKey(i, sub)] = true
	}

	visibleKeysMemo := ui.NewMemoFunc(func() []string {
		raw := subsMemo.Get()
		start := 0
		if !showAllSig.Get() && len(raw) > defaultVisibleSubsteps {
			start = len(raw) - defaultVisibleSubsteps
		}
		keys := make([]string, 0, len(raw)-start)
		for i := start; i < len(raw); i++ {
			keys = append(keys, substepStableKey(i, raw[i]))
		}
		return keys
	}, slices.Equal)

	hasOverflowMemo := ui.NewMemo(func() bool {
		return len(subsMemo.Get()) > defaultVisibleSubsteps
	})

	ui.Column().Key(rowKey+"-subs-list").Style(
		s.Width(s.Fill), s.Gap(3.5), s.Padding(3, 0, 2, 0),
	).Children(func() {
		ui.For(visibleKeysMemo, func(k string) string { return k }, func(subKey string) {
			subMemo := ui.NewMemoFunc(func() Substep {
				raw := subsMemo.Get()
				for i, sub := range raw {
					if substepStableKey(i, sub) == subKey {
						return sub
					}
				}
				return Substep{ID: subKey}
			}, func(a, b Substep) bool { return a == b })

			liveSlide := !initialKeys[subKey] && !ui.Untrack(readReduced) && ui.Untrack(stepStateMemo.Get) == StepActive
			buildSubstepRow(rowKey+"-sub-"+subKey, pal, subMemo, liveSlide, readReduced)
		})

		ui.Show(hasOverflowMemo, func() {
			toggleTextFn := func() string {
				l := labels.read()
				if showAllSig.Get() {
					return l.SubstepShowLess
				}
				return l.SubstepShowAll(len(subsMemo.Get()))
			}
			btn := ui.ButtonBase().Key(rowKey+"-subs-more").Style(
				s.Align(s.Center), s.Gap(4), s.Padding(2, 4), s.Cursor(s.CursorPointer),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RXS), s.Background(s.Transparent), s.TextColor(cur.InkFaint),
						s.Hover(s.Background(cur.CardHover), s.TextColor(cur.InkMuted)),
						s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Label(toggleTextFn)
			btn.Children(func() {
				ui.Text(toggleTextFn).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
				)
			})
			btn.OnClick(func() {
				showAllSig.Set(!showAllSig.Peek())
			})
		})
	})
}

func buildSubstepRow(
	key string,
	pal ui.Reader[theme.Palette],
	subMemo *ui.Memo[Substep],
	liveSlide bool,
	readReduced func() bool,
) {
	if !liveSlide {
		buildSubstepRowContent(key, pal, subMemo, readReduced)
		return
	}
	springSpec := ui.Animation{
		Spring:    ui.SpringOptions{Duration: planProgressSpringDur, Bounce: 0},
		NonMotion: true,
	}
	prog := ui.NewAnimated(float32(0), springSpec)
	prog.Animate(1, springSpec)

	clip := ui.Column().Key(key+"-enter").Style(s.Width(s.Fill), s.NoShrink(true))
	var innerSize ui.Reader[ui.Size]
	clip.Children(func() {
		inner := buildSubstepRowContent(key, pal, subMemo, readReduced)
		innerSize = inner.Size()
		inner.Style(
			s.When(func() bool { return prog.Get() < 0.998 },
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
			),
			ui.LiveOpacity(prog),
			ui.LivePose(func() s.Transform {
				k := prog.Get()
				if k >= 0.998 {
					return s.Transform{}
				}
				return s.Transform{Y: -substepEnterOffsetY * (1 - k)}
			}),
		)
	})
	clip.Style(s.Dynamic(func() s.Attr {
		k := prog.Get()
		if k >= 0.998 {
			return s.Attr{}
		}
		h := innerSize.Get().Height
		if h <= 0 {
			return s.Attr{}
		}
		return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), k*h)))
	}))
}

func buildSubstepRowContent(
	key string,
	pal ui.Reader[theme.Palette],
	subMemo *ui.Memo[Substep],
	readReduced func() bool,
) ui.Element {
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	row := ui.Row().Key(key).Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0),
	)
	row.Children(func() {
		ui.Icon(func() *ui.SVG {
			sub := subMemo.Get()
			return substepIcon(sub.Kind, sub.State)
		}).Style(
			s.Width(12), s.Height(12), s.Shrink(0),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				switch subMemo.Get().State {
				case SubstepRunning:
					return cur.Accent
				case SubstepFailed:
					return cur.Danger
				default:
					return cur.InkFaint
				}
			}),
			theme.HoverOf(pal),
		)

		ui.Text(func() string { return subMemo.Get().Text }).Style(
			s.FontSize(theme.FontCaption),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				switch subMemo.Get().State {
				case SubstepRunning:
					return cur.Ink.MixOklab(cur.InkMuted, 0.24)
				case SubstepFailed:
					return cur.Danger
				default:
					return cur.InkMuted
				}
			}),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			theme.HoverOf(pal),
		)

		// 进行中子活动右侧附克制的 5px 微呼吸活跃点（纯 GPU 圆点，ReduceMotion 静态，零 Mask）。
		ui.Show(func() bool { return subMemo.Get().State == SubstepRunning }, func() {
			buildSubstepLiveDot(key+"-dot", pal, subMemo, readReduced)
		})

		ui.Show(func() bool {
			sub := subMemo.Get()
			return sub.State != SubstepRunning && sub.Meta != ""
		}, func() {
			ui.Text(func() string { return subMemo.Get().Meta }).Style(
				s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
				s.TextColor(faintCol), s.SingleLine(true), s.Shrink(0),
			)
		})
	})
	return row
}

func buildSubstepLiveDot(key string, pal ui.Reader[theme.Palette], subMemo *ui.Memo[Substep], readReduced func() bool) {
	curReduced := readReduced != nil && ui.Untrack(readReduced)
	dot := ui.Box().Key(key).Style(s.Width(6), s.Height(6), s.Shrink(0))
	type dotSample struct {
		state   SubstepState
		reduced bool
	}
	ui.Watch(func() dotSample {
		return dotSample{
			state:   subMemo.Get().State,
			reduced: readReduced != nil && readReduced(),
		}
	}, func(next, _ dotSample) {
		curReduced = next.reduced
		dot.Repaint()
	})
	theme.RepaintOn(dot, pal)
	dot.Draw(func(painter *ui.Painter, r ui.Rect) {
		alpha := float32(0.75)
		if !curReduced {
			painter.AnimationFrameRate(planDecorativeFPS)
			ms := math.Mod(float64(painter.Now().UnixMilli()), substepPulsePeriodMs)
			if ms < 0 {
				ms += substepPulsePeriodMs
			}
			wave := 0.5 + 0.5*math.Sin(2*math.Pi*ms/substepPulsePeriodMs)
			alpha = float32(0.35 + 0.55*wave)
		}
		cx, cy := r.X+r.W*0.5, r.Y+r.H*0.5
		const rad float32 = 2.4
		painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, pal.Peek().Accent.Alpha(alpha), rad)
	})
}
