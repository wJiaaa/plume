// panel_plan_detail_exec.go 实现充实克制的计划节点详情查看视图：
// 顶部呈现完整计划目标与进度概览，中部呈现当前步骤的 6 态矢量图标（进行中为 3×2 六点呼吸脉冲点阵）、
// 失败报错与 Retry/Skip、设计说明与 AI 交付摘要、本步执行记录与产出文件（点击直达预览），
// 底部呈现全部步骤大纲导航，点选任意步即时切换（零三 Tab 监控后台、零套娃外框）。
package plan

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type execOutlineStep struct {
	id          string
	title       string
	state       corewf.TodoStatus
	durationSec int
}

type execStepSnap struct {
	found        bool
	step         corewf.PlanStep
	index, total int
	phase        corewf.PlanPhase
	docDir       string
	cwd          string
	fullGoal     string
	doneCount    int
	failedCount  int
	skippedCount int
	totalDoneSec int
	summary      string
	substeps     []statewf.TodoSubstepMeta
	mergedFiles  []string
	outline      []execOutlineStep
}

func execSnapEqual(a, b execStepSnap) bool {
	return a.found == b.found && a.index == b.index && a.total == b.total && a.phase == b.phase && a.docDir == b.docDir && a.cwd == b.cwd &&
		a.fullGoal == b.fullGoal && a.doneCount == b.doneCount && a.failedCount == b.failedCount &&
		a.skippedCount == b.skippedCount && a.totalDoneSec == b.totalDoneSec && a.summary == b.summary &&
		a.step.ID == b.step.ID && a.step.Title == b.step.Title && a.step.State == b.step.State &&
		a.step.DurationSec == b.step.DurationSec && a.step.Error == b.step.Error &&
		a.step.DetailMarkdown == b.step.DetailMarkdown && a.step.Note == b.step.Note &&
		a.step.AddedByAgent == b.step.AddedByAgent && a.step.UserEdited == b.step.UserEdited &&
		slices.Equal(a.mergedFiles, b.mergedFiles) && slices.Equal(a.step.Comments, b.step.Comments) &&
		slices.Equal(a.substeps, b.substeps) && slices.Equal(a.outline, b.outline)
}

type planTimelineSource struct {
	app  *state.App
	view *state.SessionView
}

func (s planTimelineSource) CacheKey() string {
	if s.view == nil {
		return ""
	}
	return s.view.UiKey()
}

func (s planTimelineSource) SessionTitle() string {
	if s.app == nil || s.view == nil || s.view.Id == "" {
		return ""
	}
	if sum, ok := s.app.FindSession(s.view.Id); ok {
		return strings.TrimSpace(sum.Title)
	}
	return ""
}

func (s planTimelineSource) FallbackModel() (string, string) {
	if s.app == nil {
		return "", ""
	}
	models := s.app.Models()
	if idx := s.app.ModelIdx(); idx >= 0 && idx < len(models) {
		return models[idx].ModelID, models[idx].Name
	}
	return "", ""
}

func (s planTimelineSource) ResolveModelName(modelID string) string {
	if s.app == nil || modelID == "" {
		return ""
	}
	for _, m := range s.app.Models() {
		if m.ModelID == modelID || m.Id == modelID {
			return m.Name
		}
	}
	return ""
}

func (s planTimelineSource) MessageCount() int {
	if s.view == nil {
		return 0
	}
	return len(s.view.Messages)
}

func (s planTimelineSource) MessageAt(msgIdx int) statewf.TodoMessageSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoMessageSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil {
		return statewf.TodoMessageSnapshot{}
	}
	return statewf.TodoMessageSnapshot{
		Valid:       true,
		ID:          m.Id,
		Mine:        m.Mine,
		Steered:     m.Steered,
		HasDelivery: m.Delivery != nil,
		HasPeer:     m.Peer != nil,
		Done:        m.Done,
		Stopped:     m.Stopped,
		Text:        m.Text,
		ModelID:     m.ModelID,
		Failed:      m.Failed,
		CreatedAt:   m.CreatedAt,
		StartedAt:   m.StartedAt,
		FinishedAt:  m.FinishedAt,
	}
}

func (s planTimelineSource) MessageSpokenText(msgIdx int) string {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return ""
	}
	return s.view.Messages[msgIdx].SpokenText()
}

func (s planTimelineSource) ToolCallCount(msgIdx int) int {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return 0
	}
	return len(s.view.Messages[msgIdx].ToolCalls)
}

func (s planTimelineSource) ToolCallAt(msgIdx, callIdx int) statewf.TodoToolCallSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoToolCallSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil || callIdx < 0 || callIdx >= len(m.ToolCalls) || m.ToolCalls[callIdx] == nil {
		return statewf.TodoToolCallSnapshot{}
	}
	tc := m.ToolCalls[callIdx]
	pa := tc.EnsureParsedArgs()
	return statewf.TodoToolCallSnapshot{
		Valid:           true,
		ID:              tc.Id,
		Name:            tc.Name,
		Status:          tc.Status,
		Summary:         tc.Summary,
		StreamedPath:    tc.StreamedPath,
		DiffPath:        tc.DiffPath,
		PartialInput:    tc.PartialInput,
		Result:          tc.Result,
		Input:           tc.Input,
		Details:         tc.Details,
		Done:            tc.Done,
		IsError:         tc.IsError,
		Pending:         tc.Pending,
		RealFailure:     tc.IsRealFailure(),
		DurationMs:      tc.DurationMs,
		StartedAt:       tc.StartedAt,
		FinishedAt:      tc.FinishedAt,
		ParsedPartial:   pa.PartialLen,
		ParsedDesc:      pa.Description,
		ParsedPath:      pa.Path,
		ParsedCommand:   pa.Command,
		ParsedBashSum:   pa.BashSummary,
		ParsedPattern:   pa.Pattern,
		ParsedQuery:     pa.Query,
		ParsedURL:       pa.URL,
		ParsedEffective: pa.Effective,
	}
}

func watchPlanActiveToolDeltas(sv *state.SessionView) {
	if sv == nil {
		return
	}
	for _, m := range sv.Messages {
		if m == nil || m.Mine {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && !tc.Done {
				_ = tc.WatchDeltaRev()
			}
		}
	}
}

func (a *view) lookupTodoTimeline(sid string) statewf.TodoTimelineSnap {
	if a == nil || a.app == nil || sid == "" {
		return statewf.TodoTimelineSnap{}
	}
	a.app.AgentRuntime.Workflow.EnsureInit()
	if sv := a.app.Views[sid]; sv != nil && len(sv.Messages) > 0 {
		// 统一走带消息签名缓存的共享时间线推导，确保弹出窗与 PhaseDone 隐藏左卡后仍完整展示耗时、摘要与产出文件。
		return statewf.ExtractTodoTimelineCached(
			a.app.AgentRuntime.Workflow.TodoCache,
			planTimelineSource{app: a.app, view: sv},
		)
	}
	if ent, ok := a.app.AgentRuntime.Workflow.TodoCache[sid]; ok {
		return ent.Timeline
	}
	if sv := a.app.Views[sid]; sv != nil {
		if uk := sv.UiKey(); uk != "" && uk != sid {
			if ent, ok := a.app.AgentRuntime.Workflow.TodoCache[uk]; ok {
				return ent.Timeline
			}
		}
	}
	return statewf.TodoTimelineSnap{}
}

func mergeUniquePlanFiles(groups ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, g := range groups {
		for _, raw := range g {
			fp := strings.TrimSpace(raw)
			if fp == "" {
				continue
			}
			if _, dup := seen[fp]; dup {
				continue
			}
			seen[fp] = struct{}{}
			out = append(out, fp)
		}
	}
	return out
}

func (a *view) readExecStepSnap(sid, stepID string, planRev func() uint64) execStepSnap {
	_ = planRev()
	_ = a.app.WatchViewsRev()
	_ = a.app.AgentRuntime.Workflow.WatchPlanModeRev()
	if sig := a.app.SessionSignal(sid); sig != nil {
		_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchTodo()
	}
	watchPlanActiveToolDeltas(a.app.Views[sid])
	plans := a.app.AgentRuntime.Workflow.Plans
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
	tl := a.lookupTodoTimeline(sid)
	fullGoal := strings.TrimSpace(up.DisplayGoal())
	if fullGoal == "" {
		fullGoal = strings.TrimSpace(tl.FullGoal)
	}
	var (
		doneCnt, failCnt, skipCnt, totalSec int
		outline                             = make([]execOutlineStep, 0, len(up.Steps))
		selIdx                              = -1
		selStep                             corewf.PlanStep
	)
	for i, step := range up.Steps {
		meta := tl.StepMeta[step.ID]
		dur := step.DurationSec
		if dur <= 0 {
			dur = meta.DurationSec
		}
		switch step.State {
		case corewf.TodoCompleted:
			doneCnt++
			if dur > 0 {
				totalSec += dur
			}
		case corewf.TodoFailed:
			failCnt++
		case corewf.TodoSkipped:
			skipCnt++
		}
		outline = append(outline, execOutlineStep{
			id: step.ID, title: step.Title, state: effectiveStepStatus(up.Phase, step.State), durationSec: dur,
		})
		if step.ID == stepID {
			selIdx = i
			selStep = corewf.ClonePlanStep(step)
			if selStep.DurationSec <= 0 && dur > 0 {
				selStep.DurationSec = dur
			}
			if selStep.Error == "" && meta.Error != "" {
				selStep.Error = meta.Error
			}
			if selStep.Note == "" && meta.Note != "" {
				selStep.Note = meta.Note
			}
		}
	}
	if totalSec <= 0 && tl.TotalDoneSec > 0 {
		totalSec = tl.TotalDoneSec
	}
	if selIdx < 0 {
		return execStepSnap{
			total: len(up.Steps), phase: up.Phase, docDir: docDir, fullGoal: fullGoal,
			doneCount: doneCnt, failedCount: failCnt, skippedCount: skipCnt, totalDoneSec: totalSec, outline: outline,
		}
	}
	selMeta := tl.StepMeta[selStep.ID]
	subs := slices.Clone(selMeta.Substeps)
	if len(subs) == 0 && len(selStep.Substeps) > 0 {
		for idx, raw := range selStep.Substeps {
			if txt := strings.TrimSpace(raw); txt != "" {
				subs = append(subs, statewf.TodoSubstepMeta{
					ID: fmt.Sprintf("lit-%s-%d", selStep.ID, idx), Kind: statewf.InferSubstepKindFromText(txt),
					Literal: txt, State: statewf.TodoSubstepDone,
				})
			}
		}
	}
	return execStepSnap{
		found: true, step: selStep, index: selIdx, total: len(up.Steps), phase: up.Phase, docDir: docDir,
		cwd: a.app.SessionCWD(sid), fullGoal: fullGoal, doneCount: doneCnt, failedCount: failCnt, skippedCount: skipCnt, totalDoneSec: totalSec,
		summary: strings.TrimSpace(selMeta.Summary), substeps: subs,
		mergedFiles: mergeUniquePlanFiles(selStep.Files, selMeta.Files), outline: outline,
	}
}

func (a *view) buildExecStepHeadCard(keyPrefix string, rc planReactiveColors, snapMemo *ui.Memo[execStepSnap], msgsFn func() locales.Messages) {
	planSectionCard(keyPrefix+"-head", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.MinWidth(0)).Children(func() {
			ui.Box().Style(s.Margin(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
				planStatusGlyph(keyPrefix+"-glyph", func() corewf.TodoStatus {
					sn := snapMemo.Get()
					return effectiveStepStatus(sn.phase, sn.step.State)
				}, a.app.ReduceMotion)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.Text(func() string { return snapMemo.Get().step.Title }).Style(
					s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35),
					s.TextColor(s.Palette.Text), s.Width(s.Fill), s.MinWidth(0),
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
								s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
							)
						})
					})
				})
			})
		})
	})
}

func (a *view) buildExecStepErrorCard(keyPrefix, sid, stepID string, rc planReactiveColors, snapMemo *ui.Memo[execStepSnap], msgsFn func() locales.Messages) {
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
			ui.Icon(icons.CircleAlert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Danger), s.NoShrink(true))
			ui.Text(func() string { return msgsFn().PlanNodeErrorHeading() }).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Danger), s.SingleLine(true),
			)
		})
		ui.Show(func() bool { return strings.TrimSpace(snapMemo.Get().step.Error) != "" }, func() {
			ui.Text(func() string { return snapMemo.Get().step.Error }).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(s.Palette.Text), s.Width(s.Fill), s.MinWidth(0),
			)
		})
		if a.host.OnRetryStep != nil || a.host.OnSkipStep != nil {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				if a.host.OnRetryStep != nil {
					action.Button(action.ButtonSpec{
						Key: keyPrefix + "-retry", Icon: icons.RotateCcw,
						Label: func() string { return msgsFn().PlanNodeRetryButton() },
						Tone:  action.TonePrimary, Size: action.SizeMD, IconSize: 12,
						OnClick: func() { a.retryPlanStep(sid, stepID) },
					})
				}
				if a.host.OnSkipStep != nil {
					action.Button(action.ButtonSpec{
						Key: keyPrefix + "-skip", Icon: icons.SkipForward,
						Label: func() string { return msgsFn().PlanNodeSkipButton() },
						Tone:  action.ToneOutline, Size: action.SizeMD, IconSize: 12,
						OnClick: func() { a.skipPlanStep(sid, stepID) },
					})
				}
			})
		}
	})
}

func (a *view) buildExecStepDesignCard(
	keyPrefix, docDir string, rc planReactiveColors, snapMemo *ui.Memo[execStepSnap],
	designMDSig *ui.Signal[string], notesKey *ui.Memo[string], msgsFn func() locales.Messages,
) {
	planSectionCard(keyPrefix+"-design", func() {
		planSectionHeading(func() string {
			sn := snapMemo.Get()
			if strings.TrimSpace(sn.step.DetailMarkdown) == "" && strings.TrimSpace(sn.step.Note) == "" && len(sn.step.Comments) == 0 && sn.summary != "" {
				return msgsFn().PlanExecDeliverySummary()
			}
			return msgsFn().PlanNodeDesignHeading()
		}, "", nil)
		ui.Show(func() bool { return strings.TrimSpace(designMDSig.Get()) != "" }, func() {
			a.buildPlanMarkdownBlock(keyPrefix+"-design-md", designMDSig, docDir)
		})
		ui.DynamicOn(notesKey.Get, func(_ string) {
			sn := ui.Untrack(snapMemo.Get)
			if strings.TrimSpace(sn.step.Note) != "" {
				ui.Text(sn.step.Note).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
			}
			if strings.TrimSpace(sn.step.DetailMarkdown) == "" && sn.summary != "" && sn.summary != strings.TrimSpace(sn.step.Note) {
				ui.Text(sn.summary).Style(s.FontSize(theme.FontBody), s.LineHeight(1.55), s.TextColor(s.Palette.Text), s.Width(s.Fill))
			}
			for idx, cm := range sn.step.Comments {
				ui.Row().Style(s.Width(s.Fill), s.Padding(5, 6), s.Gap(6), s.Align(s.Start)).Children(func() {
					ui.Text(fmt.Sprintf("#%d", idx+1)).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(rc.inkFaint), s.NoShrink(true))
					ui.Text(cm).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}

func (a *view) buildExecNodeDetail(tabID int, sid, stepID string, planRev func() uint64, scrollSt *ui.ScrollState) {
	c := ui.Current()
	rc := newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.app.AgentRuntime.Workflow.Plans
	readSnap := func() execStepSnap { return a.readExecStepSnap(sid, stepID, planRev) }

	initSnap := ui.Untrack(readSnap)
	if !initSnap.found {
		feedback.EmptyState(feedback.EmptySpec{
			Key: fmt.Sprintf("plan-exec-empty-%d", tabID), Icon: icons.ListChecks, IconSize: 26,
			Title: locales.PlanDetailNoStepSelected, PadBottom: 20,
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
		sn := snapMemo.Get()
		return sn.step.Note + "\x1f" + sn.summary + "\x1f" + strings.Join(sn.step.Comments, "\x00")
	})
	filesKey := ui.NewMemo(func() string {
		sn := snapMemo.Get()
		return sn.cwd + "\x1f" + strings.Join(sn.mergedFiles, "\x00")
	})
	showAllSubs := ui.NewSignal(false)
	subsKey := ui.NewMemo(func() string {
		sn := snapMemo.Get()
		var b strings.Builder
		fmt.Fprintf(&b, "%t|%d", showAllSubs.Get(), len(sn.substeps))
		for _, sub := range sn.substeps {
			fmt.Fprintf(&b, "|%s:%s:%d:%d:%s:%s", sub.ID, sub.Kind, sub.State, sub.DurationSec, sub.Target, sub.Literal)
		}
		return b.String()
	})

	var onOpenFile func(string)
	if a.hasOpenFileHandler() {
		onOpenFile = func(fp string) { a.openPlanFile(sid, fp) }
	}
	var onOpenTask func(string)
	if a.hasOpenTaskHandler() {
		onOpenTask = func(target string) { a.openPlanTask(sid, target) }
	}

	keyPrefix := fmt.Sprintf("plan-exec-%d-%s", tabID, stepID)
	a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
		ui.Show(func() bool {
			sn := snapMemo.Get()
			return sn.fullGoal != "" || sn.total > 1
		}, func() {
			buildPlanProgressBanner(keyPrefix+"-progress", rc, snapMemo, msgsFn)
			planLineDivider()
		})

		a.buildExecStepHeadCard(keyPrefix, rc, snapMemo, msgsFn)

		ui.Show(func() bool {
			sn := snapMemo.Get()
			return sn.step.State == corewf.TodoFailed || strings.TrimSpace(sn.step.Error) != ""
		}, func() {
			a.buildExecStepErrorCard(keyPrefix, sid, stepID, rc, snapMemo, msgsFn)
		})

		ui.Show(func() bool {
			sn := snapMemo.Get()
			return strings.TrimSpace(sn.step.DetailMarkdown) != "" || len(sn.step.Comments) > 0 ||
				strings.TrimSpace(sn.step.Note) != "" || sn.summary != ""
		}, func() {
			planLineDivider()
			a.buildExecStepDesignCard(keyPrefix, initSnap.docDir, rc, snapMemo, designMDSig, notesKey, msgsFn)
		})

		ui.Show(func() bool { return len(snapMemo.Get().substeps) > 0 }, func() {
			planLineDivider()
			planSectionCard(keyPrefix+"-activity-card", func() {
				ui.DynamicOn(subsKey.Get, func(_ string) {
					sn := ui.Untrack(snapMemo.Get)
					buildPlanStepActivitySection(keyPrefix+"-act", rc, sn.substeps, showAllSubs, msgsFn, onOpenFile, onOpenTask)
				})
			})
		})

		ui.Show(func() bool { return len(snapMemo.Get().mergedFiles) > 0 }, func() {
			planLineDivider()
			planSectionCard(keyPrefix+"-files-card", func() {
				ui.DynamicOn(filesKey.Get, func(_ string) {
					sn := ui.Untrack(snapMemo.Get)
					files, cwd := sn.mergedFiles, sn.cwd
					planSectionHeading(func() string { return msgsFn().PlanNodeFilesHeading() }, fmt.Sprintf("%d", len(files)), nil)
					ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
						for idx, fp := range files {
							if idx > 0 {
								planLineDivider()
							}
							planFileRowInDir(fmt.Sprintf("%s-cf-%d", keyPrefix, idx), fp, cwd, onOpenFile, nil)
						}
					})
				})
			})
		})

		ui.Show(func() bool {
			sn := snapMemo.Get()
			return strings.TrimSpace(sn.step.DetailMarkdown) == "" && strings.TrimSpace(sn.step.Note) == "" &&
				len(sn.step.Comments) == 0 && sn.summary == "" && len(sn.substeps) == 0 && len(sn.mergedFiles) == 0
		}, func() {
			buildPlanEmptyStepHint(keyPrefix+"-hint", rc, snapMemo, msgsFn)
		})

		ui.Show(func() bool { return len(snapMemo.Get().outline) > 1 }, func() {
			planLineDivider()
			planSectionCard(keyPrefix+"-outline-card", func() {
				buildPlanAllStepsOutline(keyPrefix+"-outline", rc, snapMemo, msgsFn, a.app.ReduceMotion, func(targetID string) {
					if plans != nil && targetID != "" && targetID != snapMemo.Peek().step.ID {
						plans.SelectStep(sid, targetID)
					}
				})
			})
		})
	})
}
