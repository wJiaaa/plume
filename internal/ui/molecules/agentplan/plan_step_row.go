// plan_step_row.go 实现按 step.ID 稳定挂载的计划步骤行：
// 固定三列网格（16px 纯净矢量状态列 / Grow(1) 主内容列 / 右对齐历史轨迹计数与 tnum 耗时列）、
// Agent 中途动态插入 260ms 滑入与 1.7s 强调底光、进行中扫光、已完成步骤点击 260ms 弹簧展开/收起历史子活动与失败态内联 Retry/Skip。
package agentplan

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const planHighlightDuration = 1700 * time.Millisecond

type stepRowArgs struct {
	cardKey         string
	stepID          string
	readStep        func() Step
	openSig         *ui.Signal[bool]
	compactFn       func() bool
	reducedFn       func() bool
	isDynamicInsert bool
	p               theme.Palette
	labels          Labels
	hooks           Hooks
	callbacks       Callbacks
}

func buildPlanStepRow(args stepRowArgs) {
	liveSlide := args.isDynamicInsert && (args.reducedFn == nil || !ui.Untrack(args.reducedFn))
	rowKey := args.cardKey + "-step-" + args.stepID
	if liveSlide {
		display.RevealEntrance(rowKey+"-enter", true, false, func() {
			buildPlanStepRowInner(args, rowKey, true)
		})
		return
	}
	buildPlanStepRowInner(args, rowKey, false)
}

func buildPlanStepRowInner(args stepRowArgs, rowKey string, playGlow bool) {
	p, labels := args.p, args.labels
	readReduced := func() bool { return args.reducedFn != nil && args.reducedFn() }
	openFn := func() bool { return args.openSig == nil || args.openSig.Get() }

	hoveredSig := ui.NewSignal(false)
	histExpandedSig := ui.NewSignal(false)

	// Agent 中途动态新增步骤首现时播放 1.7s 强调底色微光（前 15% 洗入，后 85% 自然淡出）。
	glowSpec := ui.Animation{Duration: planHighlightDuration, Ease: ui.Linear, NonMotion: true}
	glowAnim := ui.NewAnimated(float32(0), glowSpec)
	if playGlow {
		glowAnim.Animate(1, glowSpec)
	}

	stateMemo := ui.NewMemo(func() StepState { return args.readStep().State })
	titleMemo := ui.NewMemo(func() string { return args.readStep().Title })
	durMemo := ui.NewMemo(func() string { return FormatDuration(args.readStep().DurationSec) })
	badgeMemo := ui.NewMemo(func() string {
		st := args.readStep()
		if st.Note != "" {
			return st.Note
		}
		if st.AddedByAgent {
			return labels.AddedByAgent
		}
		return ""
	})
	allSubsMemo := ui.NewMemoFunc(func() []Substep {
		return args.readStep().Substeps
	}, slices.Equal)
	hasHistTraceMemo := ui.NewMemo(func() bool {
		st := stateMemo.Get()
		return (st == StepDone || st == StepSkipped) && len(allSubsMemo.Get()) > 0
	})
	subsVisibleMemo := ui.NewMemo(func() bool {
		if len(allSubsMemo.Get()) == 0 {
			return false
		}
		switch stateMemo.Get() {
		case StepActive, StepPaused, StepFailed:
			return true
		case StepDone, StepSkipped:
			return histExpandedSig.Get()
		default:
			return false
		}
	})
	isFailedMemo := ui.NewMemo(func() bool { return stateMemo.Get() == StepFailed })
	errMemo := ui.NewMemo(func() string { return args.readStep().Error })

	row := ui.Column().Key(rowKey).Style(
		s.Width(s.Fill), s.Radius(p.RSM), s.Padding(4, 6), s.Gap(2),
		s.Background(func() s.Color {
			if hoveredSig.Get() {
				return p.CardHover.Alpha(0.65)
			}
			return s.Transparent
		}),
		theme.HoverAttr(p.Animating),
	)
	if playGlow {
		row.Draw(func(painter *ui.Painter, r ui.Rect) {
			u := glowAnim.Peek()
			if u <= 0.001 || u >= 0.999 {
				return
			}
			var alpha float32
			if u < 0.15 {
				alpha = u / 0.15
			} else {
				alpha = 1 - (u-0.15)/0.85
			}
			if alpha > 0.005 {
				painter.Fill(r, p.Accent.Alpha(0.09*alpha), p.RSM)
			}
		})
		ui.Watch(glowAnim.Get, func(_, _ float32) { row.Repaint() })
	}
	row.OnHover(hoveredSig.Set)

	row.Children(func() {
		// 顶行：状态图形 + 标题 + 历史轨迹计数指示 + 耗时；当已完成步骤含历史轨迹时整条顶行可点击展开/收起。
		headerWrap := ui.Box().Style(s.Width(s.Fill))
		headerWrap.Children(func() {
			ui.Show(hasHistTraceMemo, func() {
				btn := ui.ButtonBase().Key(rowKey+"-hist-toggle").Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(0),
					s.Cursor(s.CursorPointer),
				).Label(func() string {
					return titleMemo.Get() + " · " + labels.SubstepCount(len(allSubsMemo.Get()))
				}).Expanded(histExpandedSig)
				btn.OnClick(func() {
					histExpandedSig.Set(!histExpandedSig.Peek())
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.ZIndex(1), s.Align(s.Start), s.Gap(10)).IgnoreInput(true).Children(func() {
				ui.Box().Style(s.Width(planGlyphSize), s.Height(planGlyphSize+3), s.Padding(2, 0, 0, 0), s.Shrink(0)).Children(func() {
					buildStepGlyph(rowKey+"-glyph", stateMemo.Get, openFn, readReduced, p, labels)
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					buildStepTitleLine(rowKey, titleMemo, stateMemo, args.openSig, args.compactFn, readReduced, p, labels, args.hooks)
					ui.Show(func() bool { return badgeMemo.Get() != "" }, func() {
						buildAgentAddedBadge(rowKey, badgeMemo, p, args.hooks)
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0), s.Padding(2, 0, 0, 0)).Children(func() {
					ui.Show(hasHistTraceMemo, func() {
						buildStepHistoryChip(rowKey+"-hist-chip", allSubsMemo, histExpandedSig, hoveredSig, readReduced, p, labels)
					})
					ui.Show(func() bool { return durMemo.Get() != "" }, func() {
						ui.Text(durMemo).Key(rowKey+"-dur").Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
							s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(0),
						)
					})
				})
			})
		})

		// 缩进区与步骤标题左缘严格对齐（16px 图标列 + 10px 间距 = 26px）。
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 0, planGlyphSize+10)).Children(func() {
			springCollapse(rowKey+"-subs", subsVisibleMemo.Get, readReduced, p.Float, func() {
				buildSubstepsBlock(rowKey, allSubsMemo, stateMemo, readReduced, p, labels)
			})
			springCollapse(rowKey+"-fail", isFailedMemo.Get, readReduced, p.Float, func() {
				buildFailedDetailBlock(rowKey, args.stepID, errMemo, readReduced, p, labels, args.callbacks)
			})
		})
	})
}

func buildStepHistoryChip(
	key string,
	allSubsMemo *ui.Memo[[]Substep],
	expandedSig, hoveredSig *ui.Signal[bool],
	readReduced func() bool,
	p theme.Palette,
	labels Labels,
) {
	colFn := func() s.Color {
		if hoveredSig.Get() || expandedSig.Get() {
			return p.InkMuted
		}
		return p.InkFaint
	}
	ui.Row().Key(key).Style(
		s.Align(s.Center), s.Gap(2), s.Shrink(0),
	).Children(func() {
		ui.Text(func() string {
			return labels.SubstepCount(len(allSubsMemo.Get()))
		}).Style(
			s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
			s.TextColor(colFn), s.SingleLine(true), s.Shrink(0),
			theme.HoverAttr(p.Animating),
		)
		ic := ui.Icon(icons.ChevronDown).Style(
			s.Width(10.5), s.Height(10.5), s.TextColor(colFn), s.NoShrink(true),
			theme.HoverAttr(p.Animating),
		)
		rot := theme.AnimateToOrJump(func() float32 {
			if expandedSig.Get() {
				return 180
			}
			return 0
		}, ui.Animation{Duration: planChevronRotateDur, Ease: theme.EasePlumeOut}, readReduced)
		ic.Style(ui.LivePose(func() s.Transform {
			return s.Transform{Rotate: rot.Get(), OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}))
	})
}

func buildStepTitleLine(
	rowKey string,
	titleMemo *ui.Memo[string],
	stateMemo *ui.Memo[StepState],
	openSig *ui.Signal[bool],
	compactFn, readReduced func() bool,
	p theme.Palette,
	labels Labels,
	hooks Hooks,
) {
	doneTextCol := p.Ink.Alpha(0.82).MixOklab(p.InkMuted, p.DarkMix)
	pendingTextCol := p.Ink.Alpha(0.88)

	useGlideMemo := ui.NewMemo(func() bool {
		if hooks.ActiveTitle == nil || readReduced() || (openSig != nil && !openSig.Get()) {
			return false
		}
		return stateMemo.Get() == StepActive
	})

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
		ui.Show(useGlideMemo, func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				hooks.ActiveTitle(titleMemo.Get, theme.FontControl, p.InkMuted, p.Ink, false)
			})
		}, func() {
			ui.Text(titleMemo).Key(rowKey+"-txt").Style(
				s.FontSize(theme.FontControl),
				s.FontWeight(func() s.Weight {
					switch stateMemo.Get() {
					case StepActive, StepFailed:
						return theme.WeightSemibold
					case StepPaused:
						return theme.WeightMedium
					default:
						return theme.WeightRegular
					}
				}),
				s.TextColor(func() s.Color {
					switch stateMemo.Get() {
					case StepDone:
						return doneTextCol
					case StepActive, StepPaused, StepFailed:
						return p.Ink
					case StepSkipped:
						return p.InkFaint
					default:
						return pendingTextCol
					}
				}),
				s.Grow(1), s.MinWidth(0),
				s.When(compactFn, s.SingleLine(true), s.Ellipsis("…")),
				theme.HoverAttr(p.Animating),
			)
		})

		ui.Show(func() bool { return stateMemo.Get() == StepSkipped }, func() {
			ui.Text(labels.SkippedBadge).Key(rowKey+"-skipped-tag").Style(
				s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(0),
			)
		})
	})
}

func buildAgentAddedBadge(rowKey string, badgeMemo *ui.Memo[string], p theme.Palette, hooks Hooks) {
	ui.Row().Key(rowKey+"-added").Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
		if hooks.BrandMark != nil {
			hooks.BrandMark(12, nil, nil, p, true)
		} else {
			defaultBrandMark(12, p)
		}
		ui.Text(badgeMemo).Style(
			s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
		)
	})
}

func buildFailedDetailBlock(
	rowKey, stepID string,
	errMemo *ui.Memo[string],
	readReduced func() bool,
	p theme.Palette,
	labels Labels,
	cb Callbacks,
) {
	reduced := ui.Untrack(readReduced)
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(3, 0, 2, 0)).Children(func() {
		ui.Show(func() bool { return errMemo.Get() != "" }, func() {
			ui.Row().Key(rowKey+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(5), s.MinWidth(0)).Children(func() {
				ui.Text(labels.FailedBadge).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
					s.TextColor(p.Danger), s.SingleLine(true), s.Shrink(0),
				)
				ui.Text(errMemo).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
			})
		})

		ui.Row().Key(rowKey+"-fail-actions").Style(s.Align(s.Center), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
			buildInlinePlanActionBtn(rowKey+"-retry", icons.RotateCw, labels.Retry, labels.RetryTip, true, reduced, p, func() {
				if cb.OnRetryStep != nil {
					cb.OnRetryStep(stepID)
				}
			})
			buildInlinePlanActionBtn(rowKey+"-skip", icons.SkipForward, labels.Skip, "", false, reduced, p, func() {
				if cb.OnSkipStep != nil {
					cb.OnSkipStep(stepID)
				}
			})
		})
	})
}
