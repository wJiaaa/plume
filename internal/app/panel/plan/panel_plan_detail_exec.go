// panel_plan_detail_exec.go 实现执行态/暂停态/完成态/失败态选中节点的完整执行档案：
// 实时状态徽标与耗时、失败报错高亮与内联 Retry/Skip、可折叠原始设计说明、
// 完整工具调用时间线（可展开入参/输出）、涉及文件变更与关联子智能体执行记录。
package plan

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildExecNodeDetail(tabID int, sid, stepID string, planRev func() uint64, scrollSt *ui.ScrollState) {
	c := ui.Current()
	rc := newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans, chatRev := a.AgentRuntime.Workflow.Plans, a.Signals.Signal(kit.DomainChat)

	readSnap := func() execStepSnap {
		_ = planRev()
		_ = chatRev.Get()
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
				cp := corewf.ClonePlanStep(step)
				return execStepSnap{
					found: true, step: cp, index: i, total: len(up.Steps),
					phase: up.Phase, docDir: docDir, archive: collectStepArchive(a.App, sid, cp),
				}
			}
		}
		return execStepSnap{total: len(up.Steps), phase: up.Phase, docDir: docDir}
	}

	initSnap := ui.Untrack(readSnap)
	if !initSnap.found {
		kit.PanelPlaceholder(kit.PlaceholderSpec{
			Key: fmt.Sprintf("plan-exec-empty-%d", tabID), Icon: icons.ListChecks,
			IconSize: 26, TitleFunc: locales.PlanDetailNoStepSelected, PadBottom: 20,
		})
		return
	}

	snapMemo := ui.NewMemoFunc(readSnap, execSnapEqual)
	designOpen, designMDSig := ui.NewSignal(false), ui.NewSignal(initSnap.step.DetailMarkdown)
	traceExpanded := map[string]bool{}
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

	designNotesKey := ui.NewMemo(func() string {
		st := snapMemo.Get().step
		return st.Note + "\x1f" + strings.Join(st.Comments, "\x00")
	})
	tracesKey := ui.NewMemo(func() string { return planTracesKey(snapMemo.Get().archive.Traces) })
	filesKey := ui.NewMemo(func() string { return strings.Join(snapMemo.Get().archive.Files, "\x00") })
	subsKey := ui.NewMemo(func() string { return planSubagentsKey(snapMemo.Get().archive.Subagents) })

	keyPrefix := fmt.Sprintf("plan-exec-%d-%s", tabID, stepID)
	a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
		// 1. 节点标题、实时状态图标与耗时总览头卡
		planSectionCard(keyPrefix+"-head", func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(9), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Margin(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
					planStatusGlyph(keyPrefix+"-glyph", func() corewf.TodoStatus {
						sn := snapMemo.Get()
						return effectiveStepStatus(sn.phase, sn.step.State)
					}, a.ReduceMotion)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Text(func() string { return snapMemo.Get().step.Title }).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35), s.TextColor(rc.ink), s.Width(s.Fill), s.MinWidth(0),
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
							ui.Row().Style(s.Height(theme.HeightXS), s.Padding(0, 7), s.Gap(4), s.BorderWidth(1), s.Align(s.Center), planShellBorderStyle(rc.pal)).Children(func() {
								ui.Icon(icons.Clock).Style(s.Width(11), s.Height(11), s.TextColor(rc.inkFaint), s.NoShrink(true))
								ui.Text(func() string { return formatPlanDuration(snapMemo.Get().step.DurationSec) }).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(rc.inkMuted), s.SingleLine(true))
							})
						})
						ui.Show(func() bool { return snapMemo.Get().step.AddedByAgent }, func() {
							planPillBadge(keyPrefix+"-agent-add", func() string { return msgsFn().PlanNodeAddedByAgentBadge() }, false, planVioletBadgeColors)
						})
						ui.Show(func() bool { return snapMemo.Get().step.UserEdited }, func() {
							planPillBadge(keyPrefix+"-edited", func() string { return msgsFn().PlanNodeEditedBadge() }, false, planAccentBadgeColors)
						})
					})
				})
			})
		})

		// 2. 失败报错高亮区 + 内联 Retry / Skip
		ui.Show(func() bool {
			sn := snapMemo.Get()
			return sn.step.State == corewf.TodoFailed || strings.TrimSpace(sn.step.Error) != ""
		}, func() {
			ui.Column().Key(keyPrefix+"-error-card").Style(
				s.Width(s.Fill), s.Padding(12, 14), s.Gap(9), s.BorderWidth(1), s.NoShrink(true),
				theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Danger.Alpha(theme.Lerp(0.07, 0.13, cur.DarkMix))), s.BorderColor(cur.Danger.Alpha(theme.Lerp(0.28, 0.36, cur.DarkMix))))
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(14), s.Height(14), s.TextColor(rc.danger), s.NoShrink(true))
					ui.Text(func() string { return msgsFn().PlanNodeErrorHeading() }).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(rc.danger), s.SingleLine(true))
				})
				ui.Show(func() bool { return strings.TrimSpace(snapMemo.Get().step.Error) != "" }, func() {
					ui.Text(func() string { return snapMemo.Get().step.Error }).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(rc.ink), s.Width(s.Fill), s.MinWidth(0))
				})
				if a.host.OnRetryStep != nil || a.host.OnSkipStep != nil {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						if a.host.OnRetryStep != nil {
							action.Button(action.ButtonSpec{
								Key: keyPrefix + "-retry", Icon: icons.RotateCcw, LabelFunc: func() string { return msgsFn().PlanNodeRetryButton() },
								Tone: action.TonePrimary, Size: action.SizeMD, IconSize: 12, OnClick: func() { a.host.OnRetryStep(stepID) },
							})
						}
						if a.host.OnSkipStep != nil {
							action.Button(action.ButtonSpec{
								Key: keyPrefix + "-skip", Icon: icons.SkipForward, LabelFunc: func() string { return msgsFn().PlanNodeSkipButton() },
								Tone: action.ToneOutline, Size: action.SizeMD, IconSize: 12, OnClick: func() { a.host.OnSkipStep(stepID) },
							})
						}
					})
				}
			})
		})

		// 3. 原始设计摘要（折叠查看）
		ui.Show(func() bool {
			st := snapMemo.Get().step
			return strings.TrimSpace(st.DetailMarkdown) != "" || len(st.Comments) > 0 || strings.TrimSpace(st.Note) != ""
		}, func() {
			ui.Column().Key(keyPrefix+"-design-card").Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4), s.BorderWidth(1), s.NoShrink(true), planCardBorderStyle(rc.pal)).Children(func() {
				toggleLabel := func() string { return msgsFn().PlanNodeDesignSummaryToggle() }
				toggleBtn := ui.ButtonBase().Key(keyPrefix+"-design-toggle").Label(toggleLabel).Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(3, 2), s.Cursor(s.CursorPointer), planHoverRowStyle(rc.pal, true),
				)
				toggleBtn.Children(func() {
					ui.Icon(icons.FileText).Style(s.Width(13), s.Height(13), s.TextColor(rc.inkMuted), s.NoShrink(true))
					ui.Text(toggleLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(rc.ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					action.DropdownChevron(keyPrefix+"-design-chev", designOpen, 12, rc.inkFaint)
				})
				toggleBtn.OnClick(func() { designOpen.Set(!designOpen.Peek()) })

				planSmoothCollapse(keyPrefix+"-design-collapse", designOpen.Get, a.ReduceMotion, func(cur theme.Palette) s.Color { return cur.Card }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(6, 0, 4, 0)).Children(func() {
						ui.Show(func() bool { return strings.TrimSpace(designMDSig.Get()) != "" }, func() {
							ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10), s.BorderWidth(1), planShellBorderStyle(rc.pal)).Children(func() {
								a.buildPlanMarkdownBlock(keyPrefix+"-design-md", designMDSig, initSnap.docDir)
							})
						})
						ui.DynamicOn(designNotesKey.Get, func(_ string) {
							st := ui.Untrack(snapMemo.Get).step
							if strings.TrimSpace(st.Note) != "" {
								ui.Text(st.Note).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(rc.inkMuted))
							}
							for idx, cm := range st.Comments {
								ui.Row().Style(s.Width(s.Fill), s.Padding(5, 8), s.Gap(6), s.Align(s.Start),
									theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.Shell)) })).Children(func() {
									ui.Text(fmt.Sprintf("#%d", idx+1)).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(rc.accent), s.NoShrink(true))
									ui.Text(cm).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.inkMuted), s.Grow(1), s.MinWidth(0))
								})
							}
						})
					})
				})
			})
		})

		// 4. 完整工具调用时间线与可展开入参/输出
		planSectionCard(keyPrefix+"-timeline-card", func() {
			ui.DynamicOn(tracesKey.Get, func(_ string) {
				traces := ui.Untrack(snapMemo.Get).archive.Traces
				cnt := ""
				if len(traces) > 0 {
					cnt = fmt.Sprintf("%d", len(traces))
				}
				planSectionHeading(func() string { return msgsFn().PlanNodeTimelineHeading() }, cnt, nil)
				if len(traces) == 0 {
					ui.Text(func() string { return msgsFn().PlanNodeTimelineEmpty() }).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.inkFaint))
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for idx, item := range traces {
						a.buildPlanTraceRow(fmt.Sprintf("%s-tr-%d-%s", keyPrefix, idx, item.ID), item, traceExpanded)
					}
				})
			})
		})

		// 5. 涉及文件变更列表
		ui.Show(func() bool { return len(snapMemo.Get().archive.Files) > 0 }, func() {
			planSectionCard(keyPrefix+"-files-card", func() {
				ui.DynamicOn(filesKey.Get, func(_ string) {
					files := ui.Untrack(snapMemo.Get).archive.Files
					planSectionHeading(func() string { return msgsFn().PlanNodeChangedFilesHeading() }, fmt.Sprintf("%d", len(files)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						for idx, fp := range files {
							planFileRow(fmt.Sprintf("%s-cf-%d", keyPrefix, idx), fp, a.host.OnOpenFile, nil)
						}
					})
				})
			})
		})

		// 6. 关联子智能体执行记录
		ui.Show(func() bool { return len(snapMemo.Get().archive.Subagents) > 0 }, func() {
			planSectionCard(keyPrefix+"-agents-card", func() {
				ui.DynamicOn(subsKey.Get, func(_ string) {
					subs := ui.Untrack(snapMemo.Get).archive.Subagents
					planSectionHeading(func() string { return msgsFn().PlanNodeSubagentsHeading() }, fmt.Sprintf("%d", len(subs)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for idx, sub := range subs {
							a.buildPlanSubagentRow(fmt.Sprintf("%s-ag-%d", keyPrefix, idx), sub)
						}
					})
				})
			})
		})
	})
}

func (a *view) buildPlanTraceRow(key string, tr planTraceEntry, expanded map[string]bool) {
	c, rc := ui.Current(), newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	initOpen := tr.IsError
	if expanded != nil && tr.ID != "" {
		if saved, ok := expanded[tr.ID]; ok {
			initOpen = saved
		}
	}
	openSig, icoCol := ui.NewSignal(initOpen), rc.inkMuted
	if tr.State == statewf.TodoSubstepRunning {
		icoCol = rc.accent
	} else if tr.State == statewf.TodoSubstepFailed {
		icoCol = rc.danger
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), planShellBorderStyle(rc.pal)).Children(func() {
		head := ui.ButtonBase().Key(key+"-btn").Label(tr.Summary).Style(
			s.Width(s.Fill), s.Padding(7, 9), s.Gap(7), s.Align(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(s.Transparent), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
			}),
		)
		head.Children(func() {
			ui.Icon(traceKindIcon(tr.Kind, tr.State)).Style(s.Width(13), s.Height(13), s.TextColor(icoCol), s.NoShrink(true))
			ui.Text(tr.Summary).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if tr.DurationText != "" {
				ui.Text(tr.DurationText).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(rc.inkFaint), s.SingleLine(true), s.NoShrink(true))
			}
			action.DropdownChevron(key+"-chev", openSig, 11, rc.inkFaint)
		})
		head.OnClick(func() {
			next := !openSig.Peek()
			openSig.Set(next)
			if expanded != nil && tr.ID != "" {
				expanded[tr.ID] = next
			}
		})

		planSmoothCollapse(key+"-detail", openSig.Get, a.ReduceMotion, func(cur theme.Palette) s.Color { return cur.Shell }, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(8, 10), s.Gap(7), s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(theme.ColorOf(rc.pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			).Children(func() {
				if tr.InputText != "" {
					buildTraceCodeBlock(rc, func() string { return msgsFn().PlanNodeTraceInput() }, tr.InputText, false)
				}
				if tr.OutputText != "" {
					lblFn := func() string {
						if tr.IsError {
							return msgsFn().PlanNodeTraceError()
						}
						return msgsFn().PlanNodeTraceOutput()
					}
					buildTraceCodeBlock(rc, lblFn, tr.OutputText, tr.IsError)
				}
				if tr.InputText == "" && tr.OutputText == "" {
					ui.Text(func() string { return msgsFn().PlanNodeTraceDetail() }).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.TextColor(rc.inkFaint))
					ui.Text(tr.Summary).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(rc.inkMuted))
				}
				if tr.FilePath != "" && a.host.OnOpenFile != nil {
					fp := tr.FilePath
					action.Button(action.ButtonSpec{
						Key: key + "-open-file", Icon: icons.ArrowUpRight, Label: kit.ShortenHomePath(fp),
						Tone: action.ToneOutline, Size: action.SizeXS, IconSize: 11, OnClick: func() { a.host.OnOpenFile(fp) },
					})
				}
			})
		})
	})
}

func buildTraceCodeBlock(rc planReactiveColors, labelFn func() string, body string, isErr bool) {
	lblCol := rc.inkFaint
	if isErr {
		lblCol = rc.danger
	}
	fgCol := theme.ColorOf(rc.pal, func(cur theme.Palette) s.Color {
		if isErr {
			return cur.Danger
		}
		return cur.CodeFg
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.Text(labelFn).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.TextColor(lblCol))
		ui.Box().Style(
			s.Width(s.Fill), s.Padding(7, 9), s.BorderWidth(1),
			theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
				bg, borderCol := cur.CodeBg, cur.LineSoft
				if isErr {
					bg, borderCol = cur.Danger.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix)), cur.Danger.Alpha(0.26)
				}
				return s.Of(s.Radius(cur.RXS), s.Background(bg), s.BorderColor(borderCol))
			}),
		).Selectable().Children(func() {
			ui.Text(body).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.42), s.TextColor(fgCol), s.Width(s.Fill), s.MinWidth(0))
		})
	})
}

func (a *view) buildPlanSubagentRow(key string, sub planSubagentRecord) {
	c, rc := ui.Current(), newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	dotCol := rc.ok
	if sub.State == statewf.TodoSubstepRunning {
		dotCol = rc.accent
	} else if sub.State == statewf.TodoSubstepFailed {
		dotCol = rc.danger
	}
	stTextFn := func() string {
		m := msgsFn()
		switch sub.State {
		case statewf.TodoSubstepRunning:
			return m.PlanNodeStateRunning()
		case statewf.TodoSubstepFailed:
			return m.PlanNodeStateFailed()
		default:
			return m.PlanNodeStateDone()
		}
	}
	title := sub.Task
	if sub.Role != "" && !strings.HasPrefix(title, "@"+sub.Role) {
		title = "@" + sub.Role + " · " + title
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.BorderWidth(1), s.Align(s.Center), planShellBorderStyle(rc.pal)).Children(func() {
		ui.Box().Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.AccentDim)) })).Children(func() {
			ui.Icon(icons.Bot).Style(s.Width(13), s.Height(13), s.TextColor(rc.accent), s.NoShrink(true))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(rc.ink), s.SingleLine(true), s.Ellipsis("…"))
			ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol), s.NoShrink(true))
				ui.Text(stTextFn).Style(s.FontSize(theme.FontMicro), s.TextColor(rc.inkMuted), s.SingleLine(true))
				if sub.DurationText != "" {
					ui.Text("· "+sub.DurationText).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(rc.inkFaint), s.SingleLine(true))
				}
			})
		})
		if a.host.OnOpenSubagent != nil && sub.ID != "" {
			subID := sub.ID
			action.Button(action.ButtonSpec{
				Key: key + "-open", Icon: icons.ArrowUpRight, LabelFunc: func() string { return msgsFn().PlanNodeOpenSubagent() },
				Tone: action.ToneOutline, Size: action.SizeXS, IconSize: 11, OnClick: func() { a.host.OnOpenSubagent(subID) },
			})
		}
	})
}
