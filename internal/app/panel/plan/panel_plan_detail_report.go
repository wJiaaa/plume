// panel_plan_detail_report.go 实现统一计划完整结构化完成报告视图（DetailTabReport）：
// 汇总总耗时、完成/跳过/失败统计、一句话总评、验证结论、核心产出要点、全部改动文件（点击打开）
// 与可点击直达执行档案的步骤执行清单。
package plan

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildPlanReportView(
	tabID int,
	sid string,
	planRev func() uint64,
	scrollSt *ui.ScrollState,
) {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans
	keyPrefix := fmt.Sprintf("plan-report-%d", tabID)
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	okCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ok })
	accentCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })
	onAccent := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.OnAccent })

	a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
		ui.DynamicOn(planRev, func(_ uint64) {
			if plans == nil {
				return
			}
			up := plans.ActivePlan(sid)
			if up == nil {
				return
			}
			if up.Report == nil && up.Phase != corewf.PhaseDone {
				planSectionCard(keyPrefix+"-pending", func() {
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(20, 12), s.Gap(10)).Children(func() {
						ui.Icon(icons.ListChecks).Style(s.Width(26), s.Height(26), s.TextColor(inkFaint))
						ui.Text(func() string { return msgsFn().PlanDetailReportEmpty() }).Style(
							s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted),
						)
						action.Button(action.ButtonSpec{
							Key:       keyPrefix + "-goto-overview",
							Icon:      icons.List,
							LabelFunc: func() string { return msgsFn().PlanDetailBackToOverview() },
							Tone:      action.ToneOutline,
							Size:      action.SizeMD,
							IconSize:  12.5,
							OnClick:   func() { plans.OpenOverviewView(sid) },
						})
					})
				})
				return
			}

			rep := up.Report
			if rep == nil {
				synth := corewf.SynthesizePlanReport(up, "", time.Now())
				rep = &synth
			}
			done, skipped, failed, _, totalSec := computePlanCounts(up)
			if rep.CompletedCount > 0 || rep.SkippedCount > 0 || rep.FailedCount > 0 {
				done, skipped, failed = rep.CompletedCount, rep.SkippedCount, rep.FailedCount
			}
			if rep.TotalDurationSec > 0 {
				totalSec = rep.TotalDurationSec
			}
			durText := formatPlanDuration(totalSec)

			// 1. 报告总览头卡（状态图标 + 标题 + 统计指标条 + 一句话总评）
			planSectionCard(keyPrefix+"-hero", func() {
				hasFailed := failed > 0
				heroIcon := icons.CheckBold
				if hasFailed {
					heroIcon = icons.CircleAlert
				}
				heroDiscCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					if hasFailed {
						return cur.Danger
					}
					return cur.Ok.MixOklab(s.RGB(0, 0, 0), theme.Lerp(0.30, 0.18, cur.DarkMix))
				})
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(10)).Children(func() {
					ui.Box().Style(
						s.Width(26), s.Height(26), s.Radius(13), s.Background(heroDiscCol),
						s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						ui.Icon(heroIcon).Style(s.Width(13), s.Height(13), s.TextColor(onAccent), s.NoShrink(true))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Text(func() string {
							m := msgsFn()
							if durText != "" {
								return m.PlanDetailReportDoneIn(durText)
							}
							return m.PlanDetailReportTitle()
						}).Style(
							s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
							s.FontFeatures("tnum"), s.TextColor(ink), s.SingleLine(true),
						)
						if goal := up.DisplayGoal(); goal != "" {
							ui.Text(goal).Style(
								s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkMuted),
								s.Width(s.Fill), s.MinWidth(0),
							)
						}
					})
				})

				// 统计指标行（tnum 等宽数字）
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					buildReportMetricPill(func() string { return msgsFn().PlanDetailReportCompleted() }, fmt.Sprintf("%d", done), okCol)
					if skipped > 0 {
						buildReportMetricPill(func() string { return msgsFn().PlanDetailReportSkipped() }, fmt.Sprintf("%d", skipped), inkMuted)
					}
					if failed > 0 {
						dangerCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })
						buildReportMetricPill(func() string { return msgsFn().PlanDetailReportFailed() }, fmt.Sprintf("%d", failed), dangerCol)
					}
					if durText != "" {
						buildReportMetricPill(func() string { return msgsFn().PlanDetailReportDuration() }, durText, ink)
					}
				})

				if summary := strings.TrimSpace(rep.Summary); summary != "" {
					ui.Column().Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Gap(3), s.BorderWidth(1),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
						}),
					).Children(func() {
						ui.Text(func() string { return msgsFn().PlanDetailReportSummary() }).Style(
							s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.TextColor(inkFaint),
						)
						ui.Text(summary).Style(
							s.FontSize(theme.FontSmall), s.LineHeight(1.48), s.TextColor(ink),
						)
					})
				}
			})

			// 2. 验证结论高亮卡
			if verify := strings.TrimSpace(rep.Verification); verify != "" {
				ui.Row().Key(keyPrefix+"-verify").Style(
					s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1),
					s.Align(s.Start), s.NoShrink(true),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RBtn),
							s.Background(cur.Ok.Alpha(theme.Lerp(0.08, 0.13, cur.DarkMix))),
							s.BorderColor(cur.Ok.Alpha(theme.Lerp(0.24, 0.32, cur.DarkMix))),
						)
					}),
				).Children(func() {
					ui.Icon(icons.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(okCol), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(func() string { return msgsFn().PlanDetailReportVerification() }).Style(
							s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.TextColor(okCol),
						)
						ui.Text(verify).Style(
							s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(ink),
						)
					})
				})
			}

			// 3. 结构化核心产出要点
			if len(rep.Highlights) > 0 {
				planSectionCard(keyPrefix+"-highlights", func() {
					planSectionHeading(func() string { return msgsFn().PlanDetailReportHighlights() }, fmt.Sprintf("%d", len(rep.Highlights)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for idx, item := range rep.Highlights {
							ui.Row().Key(fmt.Sprintf("%s-hl-%d", keyPrefix, idx)).Style(
								s.Width(s.Fill), s.Align(s.Start), s.Gap(7),
							).Children(func() {
								ui.Box().Style(
									s.Width(5), s.Height(5), s.Radius(2.5), s.Margin(6, 0, 0, 2),
									s.Background(accentCol), s.NoShrink(true),
								)
								ui.Text(item).Style(
									s.FontSize(theme.FontCaption), s.LineHeight(1.48),
									s.TextColor(ink), s.Grow(1), s.MinWidth(0),
								)
							})
						}
					})
				})
			}

			// 4. 全部改动文件（点击跳转）
			if files := collectAllPlanFiles(up); len(files) > 0 {
				planSectionCard(keyPrefix+"-files", func() {
					planSectionHeading(func() string { return msgsFn().PlanDetailReportFiles() }, fmt.Sprintf("%d", len(files)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						for idx, fp := range files {
							planFileRow(fmt.Sprintf("%s-f-%d", keyPrefix, idx), fp, a.host.OnOpenFile, nil)
						}
					})
				})
			}

			// 5. 报告内步骤执行清单（点击任一步骤平滑切入该节点执行档案）
			if len(up.Steps) > 0 {
				planSectionCard(keyPrefix+"-steps", func() {
					planSectionHeading(func() string { return msgsFn().PlanDetailReportStepArchive() }, fmt.Sprintf("%d", len(up.Steps)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						for idx, st := range up.Steps {
							step := st
							stepIdx := idx
							a.buildReportStepRow(fmt.Sprintf("%s-step-%d-%s", keyPrefix, stepIdx, step.ID), sid, stepIdx, up.Phase, step)
						}
					})
				})
			}
		})
	})
}

func buildReportMetricPill(labelFn func() string, value string, valCol func() s.Color) {
	pal := theme.Reader()
	ui.Row().Style(
		s.Padding(5, 9), s.Gap(6), s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(labelFn).Style(
			s.FontSize(theme.FontLabel),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			s.SingleLine(true),
		)
		ui.Text(value).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
			s.FontFeatures("tnum"), s.TextColor(valCol), s.SingleLine(true),
		)
	})
}

func (a *view) buildReportStepRow(
	key, sid string,
	idx int,
	phase corewf.PlanPhase,
	step corewf.PlanStep,
) {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans
	effSt := effectiveStepStatus(phase, step.State)
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	btn := ui.ButtonBase().Key(key).Label(step.Title).Style(
		s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.BorderWidth(1),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderColor(cur.LineSoft),
				s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating),
			)
		}),
	)
	btn.Children(func() {
		planStatusGlyphStatic(key+"-g", effSt, a.ReduceMotion)
		ui.Text(fmt.Sprintf("%d.", idx+1)).Style(
			s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.NoShrink(true),
		)
		ui.Text(step.Title).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
			s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if nSub := len(step.Substeps); nSub > 0 {
			ui.Text(func() string { return msgsFn().PlanNodeSubstepsCount(nSub) }).Style(
				s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true),
			)
		}
		if dur := formatPlanDuration(step.DurationSec); dur != "" {
			ui.Text(dur).Style(
				s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(inkMuted), s.SingleLine(true), s.NoShrink(true),
			)
		}
		ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
	})
	btn.OnClick(func() {
		if plans != nil {
			plans.SelectStep(sid, step.ID)
		}
	})
}
