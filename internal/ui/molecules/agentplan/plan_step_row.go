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
	c, p, labels := ui.Current(), args.p, args.labels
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
		s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.Radius(p.RSM), s.Padding(4, 6),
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
		buildStepLeadingColumn(rowKey, args.stepID, stateMemo, canActMemo, showRowActSig, args.openSig, readReduced, p, labels, args.callbacks)

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			buildStepTitleLine(rowKey, titleMemo, stateMemo, args.openSig, args.compactFn, readReduced, p, labels, args.hooks)

			ui.Show(func() bool { return badgeMemo.Get() != "" }, func() {
				buildAgentAddedBadge(rowKey, badgeMemo, p, args.hooks)
			})
			springCollapse(rowKey+"-subs", showSubsMemo.Get, readReduced, p.Float, func() {
				buildSubstepsBlock(rowKey, subsMemo, p)
			})
			springCollapse(rowKey+"-fail", isFailedMemo.Get, readReduced, p.Float, func() {
				buildFailedDetailBlock(rowKey, args.stepID, errMemo, readReduced, p, labels, args.callbacks)
			})
		})

		ui.Show(func() bool { return durMemo.Get() != "" }, func() {
			ui.Text(durMemo).Key(rowKey+"-dur").Style(
				s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
				s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(0), s.Padding(2, 0, 0, 0),
			)
		})
	})
}

func buildStepLeadingColumn(
	rowKey, stepID string,
	stateMemo *ui.Memo[StepState],
	canActMemo *ui.Memo[bool],
	showRowActSig, openSig *ui.Signal[bool],
	readReduced func() bool,
	p theme.Palette,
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
				s.TextColor(p.InkMuted), s.Hover(s.TextColor(p.Ink)), s.Pressed(s.TextColor(p.Ink)),
				theme.HoverAttr(p.Animating),
			).Label(actTipFn).Tooltip(actTipFn)
			btn.Children(func() {
				ui.Show(showRowActSig, func() {
					ui.Icon(func() *ui.SVG { return planActionIconForStep(stateMemo.Get()) }).Style(
						s.Width(12), s.Height(12), theme.HoverAttr(p.Animating),
					)
				}, func() {
					buildStepGlyph(rowKey+"-glyph-btn", stateMemo.Get, openFn, readReduced, p, labels)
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
			buildStepGlyph(rowKey+"-glyph", stateMemo.Get, openFn, readReduced, p, labels)
		})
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

func buildSubstepsBlock(rowKey string, subsMemo *ui.Memo[[]Substep], p theme.Palette) {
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
				ui.Icon(substepIcon(it.sub.Kind)).Style(s.Width(12.5), s.Height(12.5), s.TextColor(p.InkFaint), s.Shrink(0))
				ui.Text(it.sub.Text).Style(
					s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
			})
		})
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 0, 2, 0)).Children(func() {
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
