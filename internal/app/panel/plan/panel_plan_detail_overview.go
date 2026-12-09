// panel_plan_detail_overview.go 实现统一计划总览视图（DetailTabOverview）与全局计划汇总辅助：
// 展示计划 Goal、阶段与进度条、全部步骤精炼导航清单（点击平滑切入节点详情）及历史 Markdown 原文入口。
package plan

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func computePlanCounts(plan *corewf.UnifiedPlan) (done, skipped, failed, total, totalSec int) {
	if plan == nil {
		return 0, 0, 0, 0, 0
	}
	total = len(plan.Steps)
	for _, st := range plan.Steps {
		switch st.State {
		case corewf.TodoCompleted:
			done++
		case corewf.TodoSkipped:
			skipped++
		case corewf.TodoFailed:
			failed++
		}
		if st.DurationSec > 0 {
			totalSec += st.DurationSec
		}
	}
	if plan.Report != nil {
		if plan.Report.TotalDurationSec > totalSec {
			totalSec = plan.Report.TotalDurationSec
		}
		if done == 0 && skipped == 0 && failed == 0 {
			done, skipped, failed = plan.Report.CompletedCount, plan.Report.SkippedCount, plan.Report.FailedCount
		}
	}
	return
}

func collectAllPlanFiles(plan *corewf.UnifiedPlan) []string {
	if plan == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(f string) {
		if clean := strings.TrimSpace(f); clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	if plan.Report != nil {
		for _, f := range plan.Report.FilesChanged {
			add(f)
		}
	}
	for _, st := range plan.Steps {
		for _, f := range st.Files {
			add(f)
		}
	}
	return slices.Clip(out)
}

func (a *view) buildPlanOverviewView(
	tabID int,
	sid string,
	planRev func() uint64,
	scrollSt *ui.ScrollState,
	onOpenRawDoc func(),
) {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans
	keyPrefix := fmt.Sprintf("plan-overview-%d", tabID)
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
		ui.DynamicOn(planRev, func(_ uint64) {
			if plans == nil {
				return
			}
			st := plans.Get(sid)
			if st == nil || st.Plan == nil {
				return
			}
			up := st.Plan
			done, skipped, failed, total, totalSec := computePlanCounts(up)
			settled := done + skipped
			phase := up.Phase

			// 1. 计划 Goal 与全局进度卡片
			planSectionCard(keyPrefix+"-goal-card", func() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
					planPillBadge(
						keyPrefix+"-phase",
						func() string { return planPhaseLabel(phase, msgsFn()) },
						true,
						func(cur theme.Palette) planBadgeColors { return planPhaseColors(phase, cur) },
					)
					if model := strings.TrimSpace(up.ModelName); model != "" {
						planPillBadge(keyPrefix+"-model", func() string { return model }, false, func(cur theme.Palette) planBadgeColors {
							return planBadgeColors{fg: cur.InkMuted, bg: cur.Elevated}
						})
					}
					if dur := formatPlanDuration(totalSec); dur != "" {
						planPillBadge(keyPrefix+"-dur", func() string { return dur }, false, func(cur theme.Palette) planBadgeColors {
							return planBadgeColors{fg: cur.InkMuted, bg: cur.Shell}
						})
					}
				})

				if goal := up.DisplayGoal(); goal != "" {
					ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
						ui.Text(func() string { return msgsFn().PlanDetailGoalHeading() }).Style(
							s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.TextColor(inkFaint),
						)
						ui.Text(goal).Style(
							s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.LineHeight(1.42), s.TextColor(ink),
						)
					})
				}

				if total > 0 && phase != corewf.PhaseDraft && phase != corewf.PhaseReviewing {
					frac := float32(settled) / float32(total)
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return msgsFn().PlanDetailOverviewProgress(settled, total) }).Style(
								s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(inkMuted),
							)
							if up.Report != nil || phase == corewf.PhaseDone {
								action.Button(action.ButtonSpec{
									Key:       keyPrefix + "-open-report",
									Icon:      icons.ListChecks,
									LabelFunc: func() string { return msgsFn().PlanDetailReportTitle() },
									Tone:      action.ToneOutline,
									Size:      action.SizeXS,
									IconSize:  11,
									OnClick:   func() { plans.OpenReportView(sid) },
								})
							}
						})
						progBox := ui.Box().Key(keyPrefix+"-prog").Style(
							s.Width(s.Fill), s.Height(4), s.Radius(2), s.Overflow(s.Clip),
							s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
						)
						theme.RepaintOn(progBox, pal)
						progBox.Draw(func(painter *ui.Painter, r ui.Rect) {
							if frac <= 0 || r.W <= 0 {
								return
							}
							curP := pal.Peek()
							barCol := curP.Ink
							if phase == corewf.PhaseDone && failed == 0 {
								barCol = curP.Ok
							} else if failed > 0 {
								barCol = curP.Danger
							}
							painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(float32(4), r.W*min(float32(1), frac)), H: r.H}, barCol, 2)
						})
					})
				}
			})

			// 2. 全部步骤精炼导航列表（点击即平滑进入该节点详情）
			planSectionCard(keyPrefix+"-steps-card", func() {
				planSectionHeading(func() string { return msgsFn().PlanDetailStepsHeading() }, fmt.Sprintf("%d", total), nil)
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					for idx, item := range up.Steps {
						step := item
						stepIdx := idx
						a.buildOverviewStepRow(fmt.Sprintf("%s-step-%d-%s", keyPrefix, stepIdx, step.ID), sid, stepIdx, phase, step, st.SelectedStepID == step.ID)
					}
				})
			})

			// 3. 历史 Markdown 计划原文兼容入口
			if onOpenRawDoc != nil {
				rawLabel := func() string { return msgsFn().PlanDetailOpenRawMarkdown() }
				ui.Row().Key(keyPrefix+"-raw-entry").Style(
					s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1),
					s.Align(s.Center), s.Justify(s.SpaceBetween),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}),
				).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(7)).Children(func() {
						ui.Icon(icons.FileText).Style(s.Width(14), s.Height(14), s.TextColor(inkMuted), s.NoShrink(true))
						ui.Text(rawLabel).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted), s.SingleLine(true), s.Ellipsis("…"))
					})
					action.Button(action.ButtonSpec{
						Key: keyPrefix + "-raw-btn", Icon: icons.ArrowUpRight, LabelFunc: rawLabel,
						Tone: action.ToneOutline, Size: action.SizeSM, IconSize: 11.5, OnClick: onOpenRawDoc,
					})
				})
			}
		})
	})
}

func (a *view) buildOverviewStepRow(
	key, sid string,
	idx int,
	phase corewf.PlanPhase,
	step corewf.PlanStep,
	selected bool,
) {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans
	effSt := effectiveStepStatus(phase, step.State)
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	violet := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Violet })
	accent := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })
	chevCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		if selected {
			return cur.Ink
		}
		return cur.InkFaint
	})

	btn := ui.ButtonBase().Key(key).Label(step.Title).Style(
		s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.BorderWidth(1),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			rowBg, rowBorder := cur.Shell, cur.LineSoft
			if selected {
				// 遵循全站统一列表选中态规范（#018/#119）：柔和浅灰底色 + 右侧高亮箭头，无左侧蓝色激活竖条。
				rowBg, rowBorder = cur.CardHover, cur.Line
			}
			return s.Of(
				s.Radius(cur.RSM), s.Background(rowBg), s.BorderColor(rowBorder),
				s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating),
			)
		}),
	)
	btn.Children(func() {
		if phase == corewf.PhaseDraft || phase == corewf.PhaseReviewing {
			ui.Box().Style(
				s.Width(18), s.Height(18), s.Radius(9),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Elevated })),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(fmt.Sprintf("%d", idx+1)).Style(
					s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold),
					s.FontFeatures("tnum"), s.TextColor(inkMuted), s.SingleLine(true),
				)
			})
		} else {
			planStatusGlyphStatic(key+"-g", effSt, a.ReduceMotion)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(step.Title).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"),
			)
			if step.Suggested || step.UserEdited || step.AddedByAgent || len(step.Files) > 0 || len(step.Comments) > 0 {
				ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(5)).Children(func() {
					if step.Suggested {
						ui.Text(func() string { return msgsFn().PlanNodeSuggestedBadge() }).Style(s.FontSize(theme.FontMicro), s.TextColor(violet))
					}
					if step.UserEdited {
						ui.Text(func() string { return msgsFn().PlanNodeEditedBadge() }).Style(s.FontSize(theme.FontMicro), s.TextColor(accent))
					}
					if step.AddedByAgent {
						ui.Text(func() string { return msgsFn().PlanNodeAddedByAgentBadge() }).Style(s.FontSize(theme.FontMicro), s.TextColor(violet))
					}
					if len(step.Files) > 0 {
						fileCnt := len(step.Files)
						ui.Text(func() string { return msgsFn().PlanNodeFilesCount(fileCnt) }).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(inkFaint))
					}
					if len(step.Comments) > 0 {
						noteCnt := len(step.Comments)
						ui.Text(func() string { return msgsFn().PlanNodeNotesCount(noteCnt) }).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(inkFaint))
					}
				})
			}
		})
		if dur := formatPlanDuration(step.DurationSec); dur != "" {
			ui.Text(dur).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
		}
		ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(chevCol), s.NoShrink(true))
	})
	btn.OnClick(func() {
		if plans != nil {
			plans.SelectStep(sid, step.ID)
		}
	})
}
