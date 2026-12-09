// plan_footer.go 实现全生命周期原地无缝变形的卡片 Footer：
// Draft 态双按钮（柔和次按钮 Keep planning + 高对比实心主按钮 Approve plan，含 Reviewing 柔态反馈）
// 与 Running/Paused/Failed/Done 态（状态文案 + 单一 1px 描边 Pause/Resume 按钮）之间
// 以 260ms 临界阻尼弹簧平滑过渡；当 Done 态附带结构化 ReportData 时无缝让位于完成报告区避免信息重复。
package agentplan

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planFooterBtnHeight      float32 = 24
	planFooterIconSize       float32 = 12
	planDraftFooterBtnHeight float32 = 28
)

func buildPlanFooter(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], isDraftMemo, hasReportMemo *ui.Memo[bool],
	morphAnim *ui.Animated, compactMemo *ui.Memo[bool], ctrl *draftController,
	readReduced func() bool, labels labelSource, hooks Hooks, cb Callbacks,
) {
	withScope := theme.CaptureScope()
	showAnyFooter := ui.NewMemo(func() bool { return isDraftMemo.Get() || !hasReportMemo.Get() })
	showDraftBar := ui.NewMemo(func() bool { return isDraftMemo.Get() || morphAnim.Get() < 0.98 })
	showExecBar := ui.NewMemo(func() bool { return !isDraftMemo.Get() || morphAnim.Get() > 0.02 })
	bothBars := ui.NewMemo(func() bool { return showDraftBar.Get() && showExecBar.Get() })

	springCollapse(key+"-footer-wrap", pal, showAnyFooter.Get, readReduced, nil, func() {
		ui.Column().Key(key+"-footer").Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })))

			// Draft 双按钮与 Exec 状态+Pause/Resume 原位柔和交叉过渡，绝不出现中帧纵向裁切挤压。
			ui.Box().Style(s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center)).Children(func() {
				ui.Show(showDraftBar, func() {
					ui.Box().Key(key+"-ft-draft-layer").Style(
						s.Width(s.Fill),
						s.When(bothBars.Get, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)),
						s.Opacity(func() float32 { return max(float32(0), 1-morphAnim.Get()) }),
						ui.LivePose(func() s.Transform {
							k := morphAnim.Get()
							if k <= 0.001 || k >= 0.999 {
								return s.Transform{}
							}
							return s.Transform{Y: -3 * k}
						}),
					).IgnoreInput(func() bool { return !isDraftMemo.Get() }).Children(func() {
						withScope(func() {
							buildDraftFooterBar(key, pal, snapMemo, metricsMemo, compactMemo, ctrl, readReduced, labels, cb)
						})
					})
				})

				ui.Show(showExecBar, func() {
					ui.Box().Key(key+"-ft-exec-layer").Style(
						s.Width(s.Fill),
						s.Opacity(morphAnim.Get),
						ui.LivePose(func() s.Transform {
							k := morphAnim.Get()
							if k <= 0.001 || k >= 0.999 {
								return s.Transform{}
							}
							return s.Transform{Y: 3 * (1 - k)}
						}),
					).IgnoreInput(isDraftMemo.Get).Children(func() {
						withScope(func() {
							buildExecFooterBar(key, pal, snapMemo, metricsMemo, compactMemo, labels, hooks, cb)
						})
					})
				})
			})
		})
	})
}

func buildDraftFooterBar(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], compactMemo *ui.Memo[bool], ctrl *draftController,
	readReduced func() bool, labels labelSource, cb Callbacks,
) {
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	reviewingMemo := ui.NewMemo(func() bool { return snapMemo.Get().Reviewing })
	canApproveMemo := ui.NewMemo(func() bool {
		if reviewingMemo.Get() {
			return false
		}
		if metricsMemo.Get().hasValidSteps {
			return true
		}
		return ctrl != nil && ctrl.addingStep.Get() && strings.TrimSpace(ctrl.addDraft.Get()) != ""
	})

	ui.Row().Key(key+"-ft-draft").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
		s.Dynamic(func() s.Attr {
			if compactMemo.Get() {
				return s.Padding(8, 12)
			}
			return s.Padding(9, 16)
		}),
	).Children(func() {
		// 左侧：Reviewing 进行中微呼吸提示，或可选自定义轻提示。
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Show(reviewingMemo, func() {
				buildPulseDot(key+"-ft-review-dot", pal, reviewingMemo, readReduced)
				labels.text(func(l Labels) string { return l.ReviewingPlan }).Key(key+"-ft-reviewing").Style(
					s.FontSize(theme.FontCaption), s.TextColor(mutedCol),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}, func() {
				if labels.dynamic != nil {
					ui.Show(func() bool { return labels.read().DraftFooterHint != "" }, func() {
						labels.text(func(l Labels) string { return l.DraftFooterHint }).Style(
							s.FontSize(theme.FontCaption), s.TextColor(faintCol),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
				} else if labels.static.DraftFooterHint != "" {
					ui.Text(labels.static.DraftFooterHint).Style(
						s.FontSize(theme.FontCaption), s.TextColor(faintCol),
						s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
					)
				}
			})
		})

		// 右侧双按钮：次按钮 Keep planning（柔和浅灰圆角）+ 主按钮 Approve plan（高对比实心圆角）。
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).Children(func() {
			keepLabelFn := func() string {
				l := labels.read()
				if reviewingMemo.Get() {
					return l.ReviewingPlan
				}
				return l.KeepPlanning
			}
			keepBtn := ui.ButtonBase().Key(key+"-ft-keep").Style(
				s.Height(planDraftFooterBtnHeight), s.Padding(0, 12),
				s.Align(s.Center), s.Justify(s.Center), s.Shrink(0),
				theme.LivePressMotionState(),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					secBg := cur.CardHover.MixOklab(cur.Elevated, theme.Lerp(0.35, 0.55, cur.DarkMix))
					secHover := cur.Elevated.MixOklab(cur.Ink, theme.Lerp(0.05, 0.08, cur.DarkMix))
					secPress := cur.Elevated.MixOklab(cur.Ink, theme.Lerp(0.09, 0.14, cur.DarkMix))
					return s.Of(
						s.Radius(cur.RSM), s.Background(secBg), s.BorderWidth(1), s.BorderColor(cur.LineSoft), s.TextColor(cur.Ink),
						s.Hover(s.Background(secHover), s.BorderColor(cur.Line)),
						s.Pressed(s.Background(secPress)),
						theme.HoverAttr(cur.Animating),
					)
				}),
				s.Dynamic(func() s.Attr {
					if reviewingMemo.Get() {
						return s.Of(s.Opacity(0.55), s.Cursor(s.CursorDefault))
					}
					return s.Of(s.Opacity(1), s.Cursor(s.CursorPointer))
				}),
			).Label(keepLabelFn).Disabled(reviewingMemo)
			keepBtn.Children(func() {
				ui.Text(keepLabelFn).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
				)
			})
			keepBtn.OnClick(func() {
				if reviewingMemo.Peek() {
					return
				}
				if ctrl != nil {
					ctrl.flushPendingEdits()
				}
				if cb.OnKeepPlanning != nil {
					cb.OnKeepPlanning()
				}
			})

			approveBtn := labels.setLabel(ui.ButtonBase().Key(key+"-ft-approve").Style(
				s.Height(planDraftFooterBtnHeight), s.Padding(0, 13),
				s.Align(s.Center), s.Justify(s.Center), s.Shrink(0),
				theme.LivePressMotionState(),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM), s.Background(cur.Ink), s.TextColor(cur.Float),
						s.Hover(s.Background(cur.Ink.Alpha(0.86))),
						s.Pressed(s.Background(cur.Ink.Alpha(0.76))),
						theme.HoverAttr(cur.Animating),
					)
				}),
				s.Dynamic(func() s.Attr {
					if !canApproveMemo.Get() {
						return s.Of(s.Opacity(0.42), s.Cursor(s.CursorDefault))
					}
					return s.Of(s.Opacity(1), s.Cursor(s.CursorPointer))
				}),
			), func(l Labels) string { return l.ApprovePlan }).Disabled(func() bool { return !canApproveMemo.Get() })
			approveBtn.Children(func() {
				labels.text(func(l Labels) string { return l.ApprovePlan }).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
				)
			})
			approveBtn.OnClick(func() {
				if !canApproveMemo.Peek() {
					return
				}
				if ctrl != nil {
					ctrl.flushPendingEdits()
				}
				if cb.OnApprove != nil {
					cb.OnApprove()
				}
			})
		})
	})
}

func buildExecFooterBar(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], compactMemo *ui.Memo[bool],
	labels labelSource, hooks Hooks, cb Callbacks,
) {
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	statusTextFn := func() string { return formatFooterStatusText(snapMemo.Get(), metricsMemo.Get(), labels.read()) }

	ui.Row().Key(key+"-ft-exec").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
		s.Dynamic(func() s.Attr {
			if compactMemo.Get() {
				return s.Padding(8, 12)
			}
			return s.Padding(9, 16)
		}),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			if hooks.StatusText != nil {
				hooks.StatusText(key+"-ft-status", statusTextFn, theme.FontCaption, mutedCol)
			} else {
				ui.Text(statusTextFn).Key(key+"-ft-status").Style(
					s.FontSize(theme.FontCaption), s.TextColor(mutedCol), s.FontFeatures("tnum"),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})

		showFooterAct := ui.NewMemo(func() bool {
			sn := snapMemo.Get()
			return sn.HasHeadAction && (sn.Status == StatusRunning || sn.Status == StatusPaused || sn.Status == StatusIdle)
		})
		ui.Show(showFooterAct, func() {
			actLabelFn := func() string {
				l := labels.read()
				if snapMemo.Get().Status == StatusRunning {
					return l.Pause
				}
				return l.Resume
			}
			actIconFn := func() *ui.SVG {
				if snapMemo.Get().Status == StatusRunning {
					return icons.PauseOutline
				}
				return icons.PlayOutline
			}
			btn := ui.ButtonBase().Key(key+"-ft-act").Style(
				s.Height(planFooterBtnHeight), s.Padding(0, 10), s.Gap(5), s.Shrink(0),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				theme.LivePressMotionState(),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					btnBg := cur.Float.MixOklab(cur.Elevated, cur.DarkMix*0.35)
					btnBorderHover := cur.Line.MixOklab(cur.InkMuted, 0.28)
					return s.Of(
						s.Radius(cur.RSM), s.Background(btnBg), s.BorderWidth(1),
						s.BorderColor(cur.Line), s.TextColor(cur.Ink.Alpha(0.88)),
						s.Hover(s.Background(cur.CardHover), s.BorderColor(btnBorderHover), s.TextColor(cur.Ink)),
						s.Pressed(s.Background(cur.Elevated), s.BorderColor(btnBorderHover), s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Label(actLabelFn)
			btn.Children(func() {
				ui.Icon(actIconFn).Style(
					s.Width(planFooterIconSize), s.Height(planFooterIconSize), s.Shrink(0),
					theme.HoverOf(pal),
				)
				ui.Text(actLabelFn).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
				)
			})
			btn.OnClick(func() {
				if snapMemo.Peek().Status == StatusRunning {
					if cb.OnPause != nil {
						cb.OnPause()
					}
				} else if cb.OnResume != nil {
					cb.OnResume()
				}
			})
		})
	})
}

func buildPulseDot(key string, pal ui.Reader[theme.Palette], activeMemo *ui.Memo[bool], readReduced func() bool) {
	curReduced := readReduced != nil && ui.Untrack(readReduced)
	dot := ui.Box().Key(key).Style(s.Width(6), s.Height(6), s.Shrink(0))
	type dotSample struct {
		active  bool
		reduced bool
	}
	ui.Watch(func() dotSample {
		return dotSample{
			active:  activeMemo.Get(),
			reduced: readReduced != nil && readReduced(),
		}
	}, func(next, _ dotSample) {
		curReduced = next.reduced
		dot.Repaint()
	})
	theme.RepaintOn(dot, pal)
	dot.Draw(func(painter *ui.Painter, r ui.Rect) {
		alpha := float32(0.78)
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
