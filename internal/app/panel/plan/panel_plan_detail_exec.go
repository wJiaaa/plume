// panel_plan_detail_exec.go 实现极简纯净的计划节点详情查看视图（严格遵循终稿需求 #008）：
// 彻底砍掉冗余的工具调用时间线流水账与重复的关联子智能体卡片列表；
// 仅保留清晰的步骤状态（含与中栏同源的 3×2 六点呼吸脉冲点阵）、失败报错与 Retry/Skip、
// 计划设计说明 Markdown、节点批注与声明的目标文件清单（零套娃边框）。
package plan

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type execStepSnap struct {
	found        bool
	step         corewf.PlanStep
	index, total int
	phase        corewf.PlanPhase
	docDir       string
}

func execSnapEqual(a, b execStepSnap) bool {
	return a.found == b.found && a.index == b.index && a.total == b.total && a.phase == b.phase && a.docDir == b.docDir &&
		a.step.ID == b.step.ID && a.step.Title == b.step.Title && a.step.State == b.step.State &&
		a.step.DurationSec == b.step.DurationSec && a.step.Error == b.step.Error &&
		a.step.DetailMarkdown == b.step.DetailMarkdown && a.step.Note == b.step.Note &&
		a.step.AddedByAgent == b.step.AddedByAgent && a.step.UserEdited == b.step.UserEdited &&
		slices.Equal(a.step.Files, b.step.Files) && slices.Equal(a.step.Comments, b.step.Comments)
}

func (a *view) buildExecNodeDetail(tabID int, sid, stepID string, planRev func() uint64, scrollSt *ui.ScrollState) {
	c := ui.Current()
	rc := newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans

	readSnap := func() execStepSnap {
		_ = planRev()
		if plans == nil {
			return execStepSnap{}
		}
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return execStepSnap{}
		}
		up, docDir := st.Plan, ""
		if strings.TrimSpace(up.PlanFile) != "" {
			docDir = filepath.Dir(up.PlanFile)
		}
		for i, step := range up.Steps {
			if step.ID == stepID {
				return execStepSnap{
					found: true, step: corewf.ClonePlanStep(step), index: i, total: len(up.Steps),
					phase: up.Phase, docDir: docDir,
				}
			}
		}
		return execStepSnap{total: len(up.Steps), phase: up.Phase, docDir: docDir}
	}

	initSnap := ui.Untrack(readSnap)
	if !initSnap.found {
		kit.PanelPlaceholder(kit.PlaceholderSpec{
			Key:       fmt.Sprintf("plan-exec-empty-%d", tabID),
			Icon:      icons.ListChecks,
			IconSize:  26,
			Title:     locales.PlanDetailNoStepSelected,
			PadBottom: 20,
		})
		return
	}

	snapMemo := ui.NewMemoFunc(readSnap, execSnapEqual)
	designMDSig := ui.NewSignal(initSnap.step.DetailMarkdown)
	firstDesign := true
	ui.Watch(func() string { return snapMemo.Get().step.DetailMarkdown }, func(next, _ string) {
		if firstDesign {
			firstDesign = false
			return
		}
		if designMDSig.Peek() != next {
			designMDSig.Set(next)
		}
	})

	notesKey := ui.NewMemo(func() string {
		st := snapMemo.Get().step
		return st.Note + "\x1f" + strings.Join(st.Comments, "\x00")
	})
	filesKey := ui.NewMemo(func() string { return strings.Join(snapMemo.Get().step.Files, "\x00") })

	keyPrefix := fmt.Sprintf("plan-exec-%d-%s", tabID, stepID)
	a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
		// 1. 节点标题、与中栏同源的 3×2 六点脉冲状态图标与极简元信息（零套娃边框）
		planSectionCard(keyPrefix+"-head", func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Margin(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
					planStatusGlyph(keyPrefix+"-glyph", func() corewf.TodoStatus {
						sn := snapMemo.Get()
						return effectiveStepStatus(sn.phase, sn.step.State)
					}, a.ReduceMotion)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Text(func() string { return snapMemo.Get().step.Title }).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35),
						s.TextColor(rc.ink), s.Width(s.Fill), s.MinWidth(0),
					)
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
						planPillBadge(keyPrefix+"-pos", func() string {
							sn := snapMemo.Get()
							return msgsFn().PlanDetailStepCounter(sn.index+1, sn.total)
						}, false, planMutedBadgeColors)
						planPillBadge(keyPrefix+"-st", func() string {
							sn := snapMemo.Get()
							return planStepStateLabel(effectiveStepStatus(sn.phase, sn.step.State), msgsFn())
						}, true, func(cur theme.Palette) planBadgeColors {
							sn := snapMemo.Get()
							return planStepStateColors(effectiveStepStatus(sn.phase, sn.step.State), cur)
						})
						ui.Show(func() bool { return formatPlanDuration(snapMemo.Get().step.DurationSec) != "" }, func() {
							ui.Row().Style(s.Height(theme.HeightXS), s.Padding(0, 4), s.Gap(4), s.Align(s.Center)).Children(func() {
								ui.Icon(icons.Clock).Style(s.Width(11), s.Height(11), s.TextColor(rc.inkFaint), s.NoShrink(true))
								ui.Text(func() string { return formatPlanDuration(snapMemo.Get().step.DurationSec) }).Style(
									s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(rc.inkMuted), s.SingleLine(true),
								)
							})
						})
					})
				})
			})
		})

		// 2. 失败报错区 + 内联 Retry / Skip（仅在失败态呈现）
		ui.Show(func() bool {
			sn := snapMemo.Get()
			return sn.step.State == corewf.TodoFailed || strings.TrimSpace(sn.step.Error) != ""
		}, func() {
			ui.Column().Key(keyPrefix+"-error-card").Style(
				s.Width(s.Fill), s.Padding(12, 14), s.Gap(9), s.BorderWidth(1), s.NoShrink(true),
				theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RBtn),
						s.Background(cur.Danger.Alpha(theme.Lerp(0.07, 0.13, cur.DarkMix))),
						s.BorderColor(cur.Danger.Alpha(theme.Lerp(0.28, 0.36, cur.DarkMix))),
					)
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(14), s.Height(14), s.TextColor(rc.danger), s.NoShrink(true))
					ui.Text(func() string { return msgsFn().PlanNodeErrorHeading() }).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(rc.danger), s.SingleLine(true),
					)
				})
				ui.Show(func() bool { return strings.TrimSpace(snapMemo.Get().step.Error) != "" }, func() {
					ui.Text(func() string { return snapMemo.Get().step.Error }).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(rc.ink), s.Width(s.Fill), s.MinWidth(0),
					)
				})
				if a.host.OnRetryStep != nil || a.host.OnSkipStep != nil {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						if a.host.OnRetryStep != nil {
							action.Button(action.ButtonSpec{
								Key:      keyPrefix + "-retry",
								Icon:     icons.RotateCcw,
								Label:    func() string { return msgsFn().PlanNodeRetryButton() },
								Tone:     action.TonePrimary,
								Size:     action.SizeMD,
								IconSize: 12,
								OnClick:  func() { a.host.OnRetryStep(stepID) },
							})
						}
						if a.host.OnSkipStep != nil {
							action.Button(action.ButtonSpec{
								Key:      keyPrefix + "-skip",
								Icon:     icons.SkipForward,
								Label:    func() string { return msgsFn().PlanNodeSkipButton() },
								Tone:     action.ToneOutline,
								Size:     action.SizeMD,
								IconSize: 12,
								OnClick:  func() { a.host.OnSkipStep(stepID) },
							})
						}
					})
				}
			})
		})

		// 3. 计划节点设计说明与批注（直出纯净文档正文，零套娃外框）
		ui.Show(func() bool {
			st := snapMemo.Get().step
			return strings.TrimSpace(st.DetailMarkdown) != "" || len(st.Comments) > 0 || strings.TrimSpace(st.Note) != ""
		}, func() {
			planLineDivider()
			planSectionCard(keyPrefix+"-design", func() {
				planSectionHeading(func() string { return msgsFn().PlanNodeDesignHeading() }, "", nil)
				ui.Show(func() bool { return strings.TrimSpace(designMDSig.Get()) != "" }, func() {
					a.buildPlanMarkdownBlock(keyPrefix+"-design-md", designMDSig, initSnap.docDir)
				})
				ui.DynamicOn(notesKey.Get, func(_ string) {
					st := ui.Untrack(snapMemo.Get).step
					if strings.TrimSpace(st.Note) != "" {
						ui.Text(st.Note).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(rc.inkMuted))
					}
					for idx, cm := range st.Comments {
						ui.Row().Style(s.Width(s.Fill), s.Padding(5, 6), s.Gap(6), s.Align(s.Start)).Children(func() {
							ui.Text(fmt.Sprintf("#%d", idx+1)).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(rc.inkFaint), s.NoShrink(true))
							ui.Text(cm).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(rc.inkMuted), s.Grow(1), s.MinWidth(0))
						})
					}
				})
			})
		})

		// 4. 计划节点声明的目标文件清单（极简无框 + 1px 行分隔，点击打开预览）
		ui.Show(func() bool { return len(snapMemo.Get().step.Files) > 0 }, func() {
			planLineDivider()
			planSectionCard(keyPrefix+"-files-card", func() {
				ui.DynamicOn(filesKey.Get, func(_ string) {
					files := ui.Untrack(snapMemo.Get).step.Files
					planSectionHeading(func() string { return msgsFn().PlanNodeFilesHeading() }, fmt.Sprintf("%d", len(files)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
						for idx, fp := range files {
							if idx > 0 {
								planLineDivider()
							}
							planFileRow(fmt.Sprintf("%s-cf-%d", keyPrefix, idx), fp, a.host.OnOpenFile, nil)
						}
					})
				})
			})
		})
	})
}
