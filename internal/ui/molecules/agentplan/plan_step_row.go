// plan_step_row.go 实现按 step.ID 稳定挂载的计划步骤行：
// 固定三列网格（16px 状态列 / Grow(1) 主内容列 / 右对齐 tnum 耗时列）、
// Agent 中途动态插入 260ms 高度滑入与 1.6s 强调底光、进行中扫光、子活动平滑展开与失败态内联 Retry/Skip 操作。
package agentplan

import (
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planHighlightDuration = 1700 * time.Millisecond
	planHoverActionDelay  = 1000 * time.Millisecond
)

type stepRowArgs struct {
	cardKey         string
	stepID          string
	pal             ui.Reader[theme.Palette]
	readStep        func() Step
	openSig         *ui.Signal[bool]
	compactFn       func() bool
	reducedFn       func() bool
	isDynamicInsert bool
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
	c, pal, labels := ui.Current(), args.pal, args.labels
	readReduced := func() bool { return args.reducedFn != nil && args.reducedFn() }

	hoveredSig := ui.NewSignal(false)
	showRowActSig := ui.NewSignal(false)
	var cancelHover func()
	stopHover := func() {
		if cancelHover != nil {
			cancelHover()
			cancelHover = nil
		}
	}
	ui.OnCleanup(stopHover)

	// Agent 中途动态新增步骤首现时播放 1.7s 强调底色微光（前 15% 洗入，后 85% 自然淡出）。
	glowSpec := ui.Animation{Duration: planHighlightDuration, Ease: ui.Linear, NonMotion: true}
	glowAnim := ui.NewAnimated(float32(0), glowSpec)
	if playGlow {
		glowAnim.Animate(1, glowSpec)
	}

	stateMemo := ui.NewMemo(func() StepState { return args.readStep().State })
	titleMemo := ui.NewMemo(func() string { return args.readStep().Title })
	durMemo := ui.NewMemo(func() string { return FormatDuration(args.readStep().DurationSec) })
	canActMemo := ui.NewMemo(func() bool {
		st := args.readStep()
		return st.CanAct && (st.State == StepActive || st.State == StepPaused || st.State == StepFailed)
	})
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
	subsMemo := ui.NewMemoFunc(func() []Substep {
		st := args.readStep()
		if st.State != StepActive && st.State != StepPaused && st.State != StepFailed {
			return nil
		}
		return st.Substeps
	}, slices.Equal)
	showSubsMemo := ui.NewMemo(func() bool { return len(subsMemo.Get()) > 0 })
	isFailedMemo := ui.NewMemo(func() bool { return stateMemo.Get() == StepFailed })
	errMemo := ui.NewMemo(func() string { return args.readStep().Error })

	row := ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.Padding(4, 6),
		s.Radius(func() float32 { return pal.Get().RSM }),
		s.Background(func() s.Color {
			if hoveredSig.Get() {
				return pal.Get().CardHover.Alpha(0.65)
			}
			return s.Transparent
		}),
		theme.HoverOf(pal),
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
				cur := pal.Peek()
				painter.Fill(r, cur.Accent.Alpha(0.09*alpha), cur.RSM)
			}
		})
		ui.Watch(glowAnim.Get, func(_, _ float32) { row.Repaint() })
		theme.RepaintOn(row, pal)
	}

	row.OnHover(func(in bool) {
		hoveredSig.Set(in)
		stopHover()
		if !in {
			showRowActSig.Set(false)
			return
		}
		if canActMemo.Peek() {
			cancelHover = c.After(planHoverActionDelay, func() {
				cancelHover = nil
				if hoveredSig.Peek() && canActMemo.Peek() {
					showRowActSig.Set(true)
				}
			})
		}
	})

	row.Children(func() {
		buildStepLeadingColumn(rowKey, args.stepID, pal, stateMemo, canActMemo, showRowActSig, args.openSig, readReduced, labels, args.callbacks)

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			buildStepTitleLine(rowKey, pal, titleMemo, stateMemo, args.openSig, args.compactFn, readReduced, labels, args.hooks)

			ui.Show(func() bool { return badgeMemo.Get() != "" }, func() {
				buildAgentAddedBadge(rowKey, pal, badgeMemo, args.hooks)
			})
			springCollapse(rowKey+"-subs", pal, showSubsMemo.Get, readReduced, func() {
				buildSubstepsBlock(rowKey, pal, subsMemo)
			})
			springCollapse(rowKey+"-fail", pal, isFailedMemo.Get, readReduced, func() {
				buildFailedDetailBlock(rowKey, args.stepID, pal, errMemo, labels, args.callbacks)
			})
		})

		ui.Show(func() bool { return durMemo.Get() != "" }, func() {
			ui.Text(durMemo).Key(rowKey+"-dur").Style(
				s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true), s.Shrink(0), s.Padding(2, 0, 0, 0),
			)
		})
	})
}

func buildStepLeadingColumn(
	rowKey, stepID string,
	pal ui.Reader[theme.Palette],
	stateMemo *ui.Memo[StepState],
	canActMemo *ui.Memo[bool],
	showRowActSig, openSig *ui.Signal[bool],
	readReduced func() bool,
	labels Labels,
	cb Callbacks,
) {
	openFn := func() bool { return openSig == nil || openSig.Get() }
	ui.Box().Style(s.Width(planGlyphSize), s.Height(planGlyphSize+3), s.Padding(2, 0, 0, 0), s.Shrink(0)).Children(func() {
		ui.Show(canActMemo, func() {
			actTipFn := func() string {
				switch stateMemo.Get() {
				case StepActive:
					return labels.Pause
				case StepFailed:
					return labels.RetryTip
				default:
					return labels.Resume
				}
			}
			btn := ui.ButtonBase().Key(rowKey+"-act").Style(
				s.Width(planGlyphSize), s.Height(planGlyphSize),
				s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.TextColor(cur.InkMuted),
						s.Hover(s.TextColor(cur.Ink)), s.Pressed(s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Label(actTipFn).Tooltip(actTipFn)
			btn.Children(func() {
				ui.Show(showRowActSig, func() {
					ui.Icon(func() *ui.SVG { return planActionIconForStep(stateMemo.Get()) }).Style(
						s.Width(12), s.Height(12), theme.HoverOf(pal),
					)
				}, func() {
					buildStepGlyph(rowKey+"-glyph-btn", pal, stateMemo.Get, openFn, readReduced, labels)
				})
			})
			btn.OnClick(func() {
				switch stateMemo.Peek() {
				case StepActive:
					if cb.OnPause != nil {
						cb.OnPause()
					}
				case StepFailed:
					if cb.OnRetryStep != nil {
						cb.OnRetryStep(stepID)
					}
				default:
					if cb.OnResume != nil {
						cb.OnResume()
					}
				}
			})
		}, func() {
			buildStepGlyph(rowKey+"-glyph", pal, stateMemo.Get, openFn, readReduced, labels)
		})
	})
}

func buildStepTitleLine(
	rowKey string,
	pal ui.Reader[theme.Palette],
	titleMemo *ui.Memo[string],
	stateMemo *ui.Memo[StepState],
	openSig *ui.Signal[bool],
	compactFn, readReduced func() bool,
	labels Labels,
	hooks Hooks,
) {
	useGlideMemo := ui.NewMemo(func() bool {
		if hooks.ActiveTitle == nil || readReduced() || (openSig != nil && !openSig.Get()) {
			return false
		}
		return stateMemo.Get() == StepActive
	})
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
		ui.Show(useGlideMemo, func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				hooks.ActiveTitle(titleMemo.Get, theme.FontControl, mutedCol, inkCol)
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
					cur := pal.Get()
					switch stateMemo.Get() {
					case StepDone:
						return cur.Ink.Alpha(0.82).MixOklab(cur.InkMuted, cur.DarkMix)
					case StepActive, StepPaused, StepFailed:
						return cur.Ink
					case StepSkipped:
						return cur.InkFaint
					default:
						return cur.Ink.Alpha(0.88)
					}
				}),
				s.Grow(1), s.MinWidth(0),
				s.When(compactFn, s.SingleLine(true), s.Ellipsis("…")),
				theme.HoverOf(pal),
			)
		})

		ui.Show(func() bool { return stateMemo.Get() == StepSkipped }, func() {
			ui.Text(labels.SkippedBadge).Key(rowKey+"-skipped-tag").Style(
				s.FontSize(theme.FontLabel),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true), s.Shrink(0),
			)
		})
	})
}

func buildAgentAddedBadge(rowKey string, pal ui.Reader[theme.Palette], badgeMemo *ui.Memo[string], hooks Hooks) {
	ui.Row().Key(rowKey+"-added").Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
		if hooks.BrandMark != nil {
			hooks.BrandMark(12, nil, nil)
		} else {
			defaultBrandMark(12, pal)
		}
		ui.Text(badgeMemo).Style(
			s.FontSize(theme.FontLabel),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
		)
	})
}

func buildSubstepsBlock(rowKey string, pal ui.Reader[theme.Palette], subsMemo *ui.Memo[[]Substep]) {
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	type indexedSub struct {
		idx int
		sub Substep
	}
	itemsMemo := ui.NewMemoFunc(func() []indexedSub {
		raw := subsMemo.Get()
		out := make([]indexedSub, len(raw))
		for i, sub := range raw {
			out[i] = indexedSub{idx: i, sub: sub}
		}
		return out
	}, slices.Equal)

	ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Padding(2, 0, 2, 0)).Children(func() {
		ui.For(itemsMemo, func(it indexedSub) string {
			return fmt.Sprintf("%d:%d:%s", it.idx, it.sub.Kind, it.sub.Text)
		}, func(it indexedSub) {
			ui.Row().Key(fmt.Sprintf("%s-sub-%d", rowKey, it.idx)).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0),
			).Children(func() {
				ui.Icon(substepIcon(it.sub.Kind)).Style(s.Width(12.5), s.Height(12.5), s.TextColor(faintCol), s.Shrink(0))
				ui.Text(it.sub.Text).Style(
					s.FontSize(theme.FontCaption), s.TextColor(mutedCol),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
			})
		})
	})
}

func buildFailedDetailBlock(
	rowKey, stepID string,
	pal ui.Reader[theme.Palette],
	errMemo *ui.Memo[string],
	labels Labels,
	cb Callbacks,
) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 0, 2, 0)).Children(func() {
		ui.Show(func() bool { return errMemo.Get() != "" }, func() {
			ui.Row().Key(rowKey+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(5), s.MinWidth(0)).Children(func() {
				ui.Text(labels.FailedBadge).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })),
					s.SingleLine(true), s.Shrink(0),
				)
				ui.Text(errMemo).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					s.Grow(1), s.MinWidth(0),
				)
			})
		})

		ui.Row().Key(rowKey+"-fail-actions").Style(s.Align(s.Center), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
			buildInlinePlanActionBtn(rowKey+"-retry", pal, icons.RotateCw, labels.Retry, labels.RetryTip, true, func() {
				if cb.OnRetryStep != nil {
					cb.OnRetryStep(stepID)
				}
			})
			buildInlinePlanActionBtn(rowKey+"-skip", pal, icons.SkipForward, labels.Skip, "", false, func() {
				if cb.OnSkipStep != nil {
					cb.OnSkipStep(stepID)
				}
			})
		})
	})
}
