// todo_card.go 实现统一计划与待办清单的严格互斥落位装配层，委托 L2 agentplan.Card 常驻渲染、
// 同实例原地无缝变形（Draft ↔ Reviewing ↔ Running ↔ Paused ↔ Done）以及全生命周期回调与双栏联动接线。
package cards

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/agentplan"
	"plume/internal/ui/tokens/theme"
)

const (
	// TodoFloatMinColumnWidth 对话列宽达到 772px（320+32+420）时旧待办卡片右上角悬浮，窄于此宽度回落至输入框上方。
	TodoFloatMinColumnWidth float32 = 772
	todoCardTranscriptMaxH  float32 = 420
	todoEnterOffsetY        float32 = 8
)

type todoCardMotionState struct {
	lastSID                string
	hadOpen, pendingAppear bool
}

func (m *todoCardMotionState) recordEmpty(sid string) {
	m.lastSID, m.hadOpen, m.pendingAppear = sid, false, false
}
func (m *todoCardMotionState) recordVisible(sid string) {
	if !m.hadOpen {
		m.pendingAppear = m.lastSID == sid
	}
	m.lastSID, m.hadOpen = sid, true
}

// attachTodoEnterEffect 仅在同一会话从无待办变为有待办时播放纯 GPU Y(+8→0) + Opacity(0→1) 入场，零 Scale、零离屏 clipMasker。
func attachTodoEnterEffect(card ui.Element, mst *todoCardMotionState, reduced bool) {
	if mst == nil || !mst.pendingAppear || reduced {
		if mst != nil {
			mst.pendingAppear = false
		}
		return
	}
	mst.pendingAppear = false
	enterSpec := ui.Animation{Duration: theme.CardEnterDuration, Ease: theme.EasePlumeOut}
	prog := ui.NewAnimated(0, enterSpec)
	prog.Animate(1, enterSpec)
	card.Style(ui.LiveOpacity(prog), ui.LivePose(func() s.Transform {
		if k := prog.Get(); k < 0.999 {
			return s.Transform{Y: todoEnterOffsetY * (1 - k)}
		}
		return s.Transform{}
	}))
}

// HasOpenSessionTodos 报告非统一计划会话是否存在尚未全部完结的旧待办清单（供输入框上方兼容回落条判断，统一计划永不占输入框上方）。
func HasOpenSessionTodos(a *state.App, view *state.SessionView) bool {
	if HasActiveUnifiedPlan(a, view, "") {
		return false
	}
	return workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// BuildFloatingTodoCard 在对话列宽 >= 772px 且环境卡片未并排停靠时渲染右上角待办浮卡（静态宽兼容入口）。
func BuildFloatingTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth, colHeight float32) {
	BuildFloatingTodoCardLive(a, h, view, func() float32 { return colWidth }, func() float32 { return colHeight })
}

// BuildFloatingTodoCardLive 订阅主列实时响应式宽/高信号，与对话流统一计划卡及内联待办卡架构级严格互斥。
func BuildFloatingTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn, colHeightFn func() float32) {
	if a == nil {
		return
	}
	pal, renderPane := theme.Reader(), a.Overlays.RenderPane
	readRed := reducedReader(a, pal, false)
	a.AgentRuntime.Workflow.EnsureInit()
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planSessionKey(view, ""))
	mst := &todoCardMotionState{}
	snapMemo := ui.NewMemo(func() statewf.TodoFloatGeom {
		_, _, _, _, _ = a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainLayout), planSig.Get()
		envState := a.EnvCardStateFor(renderPane)
		cw, ch := float32(0), float32(0)
		if colWidthFn != nil {
			cw = colWidthFn()
		}
		if colHeightFn != nil {
			ch = colHeightFn()
		}
		if HasActiveUnifiedPlan(a, view, "") || ResolveTodoPlacement(a, envState != nil && envState.DockedActive, cw) != TodoPlacementFloating {
			return statewf.TodoFloatGeom{}
		}
		sid := ""
		if view != nil {
			sid = view.UiKey()
		}
		if !workflow.HasOpenTodos(ExtractSessionTodosCached(a, view)) {
			mst.recordEmpty(sid)
			return statewf.TodoFloatGeom{}
		}
		mst.recordVisible(sid)
		if envState != nil {
			return statewf.ComputeFloatingTodoGeom(envState.OverlayVisible, envState.LastCardHeight, sid, ch)
		}
		return statewf.ComputeFloatingTodoGeom(false, 0, sid, ch)
	})

	ui.Box().Key("todo-float-slot").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(24)).PassThrough(true).Children(func() {
		ui.Show(func() bool { return snapMemo.Get().Visible }, func() {
			posAnim := ui.Animation{Duration: theme.CardEnterDuration, Ease: anim.EasePlumeOut}
			curTop := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().Top }, posAnim, readRed)
			curRight := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().Right }, posAnim, readRed)
			curW := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().Width }, posAnim, readRed)
			ui.Box().Key("todo-float-anchor").Style(
				s.Position(s.Absolute), s.ZIndex(24),
				s.Top(func() s.Length { return s.Px(curTop.Get()) }),
				s.Right(func() s.Length { return s.Px(curRight.Get()) }),
				s.Width(func() s.Length { return s.Px(curW.Get()) }),
			).Children(func() {
				buildTodoCardShell(a, h.orEmpty(), view, mst, true, true, func() float32 { return snapMemo.Get().ListMaxH })
			})
		})
	})
}

// BuildDockedTodoCard 在宽屏并排环境卡片下方同栏流式渲染旧待办卡片（存在统一计划时让位给对话流）。
func BuildDockedTodoCard(a *state.App, h *Host, view *state.SessionView, stageHeight float32) {
	if a == nil {
		return
	}
	mst := &todoCardMotionState{}
	listMaxH := statewf.ClampTodoListMaxH(stageHeight, stageHeight*statewf.TodoCardListVHFraction-statewf.TodoCardChromeHeight)
	buildTodoSlot(a, h, view, mst, "todo-dock-slot", true, true,
		func() bool { return !HasActiveUnifiedPlan(a, view, "") && !a.Prefs.TodoInTranscript() },
		func() float32 { return listMaxH })
}

// BuildInlineTodoCard 在对话列宽 < 772px 时于输入框上方紧凑渲染旧待办卡片（静态宽兼容入口）。
func BuildInlineTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth float32) {
	BuildInlineTodoCardLive(a, h, view, func() float32 { return colWidth }, nil)
}

// BuildInlineTodoCardLive 订阅主列实时宽信号；存在统一计划（含 Draft/Running/Done）时严禁占输入框上方空间。
func BuildInlineTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn func() float32, suppressedFn func() bool) {
	if a == nil {
		return
	}
	renderPane, mst, winSize := a.Overlays.RenderPane, &todoCardMotionState{}, ui.Current().Size()
	buildTodoSlot(a, h, view, mst, "todo-inline-slot", false, false, func() bool {
		_, _ = a.Signals.Watch(kit.DomainLayout), a.Signals.Watch(kit.DomainOverlays)
		if HasActiveUnifiedPlan(a, view, "") || (suppressedFn != nil && suppressedFn()) {
			return false
		}
		envState := a.EnvCardStateFor(renderPane)
		cw := float32(0)
		if colWidthFn != nil {
			cw = colWidthFn()
		}
		return ResolveTodoPlacement(a, envState != nil && envState.DockedActive, cw) == TodoPlacementInline
	}, func() float32 { return statewf.ClampTodoListMaxH(winSize.Get().Height, statewf.TodoCardListMaxHeight) })
}

// BuildTranscriptTodoCard 在对话流上下文区常驻渲染统一 Agent Plan 全生命周期卡片（Draft/Reviewing/Running/Paused/Done），
// 全程复用同一组件实例，实现 Approve plan 原地无缝变形（0 销毁重建、0 瞬移、0 压盖输入框）。
func BuildTranscriptTodoCard(a *state.App, h *Host, view *state.SessionView) {
	if a == nil || view == nil {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	planKey := planSessionKey(view, "")
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planKey)
	mst := &todoCardMotionState{}
	visibleMemo := ui.NewMemo(func() bool {
		_, _, _, _ = a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays), planSig.Get()
		if !ShouldEmbedPlanInTranscript(a, view, planKey) {
			mst.recordEmpty(view.UiKey())
			return false
		}
		mst.recordVisible(view.UiKey())
		return true
	})
	ui.Box().Key("todo-transcript-slot").Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Show(visibleMemo, func() {
			buildTodoCardShell(a, h.orEmpty(), view, mst, false, false, func() float32 { return todoCardTranscriptMaxH })
		})
	})
}

func buildTodoSlot(a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState, slotKey string, floating, compactHint bool, allowed func() bool, listMaxH func() float32) {
	a.AgentRuntime.Workflow.EnsureInit()
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planSessionKey(view, ""))
	visibleMemo := ui.NewMemo(func() bool {
		_, _, _ = a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainChat), planSig.Get()
		if !allowed() {
			return false
		}
		sid := ""
		if view != nil {
			sid = view.UiKey()
		}
		if !workflow.HasOpenTodos(ExtractSessionTodosCached(a, view)) {
			mst.recordEmpty(sid)
			return false
		}
		mst.recordVisible(sid)
		return true
	})
	ui.Box().Key(slotKey).Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Show(visibleMemo, func() { buildTodoCardShell(a, h.orEmpty(), view, mst, floating, compactHint, listMaxH) })
	})
}

// buildTodoCardShell 挂载常驻 agentplan.Card，内部响应 Runtime.Plans 与会话信号局部增量更新，彻底消除整卡销毁重建。
func buildTodoCardShell(a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState, floating, compactHint bool, listMaxHFn func() float32) {
	if view == nil {
		return
	}
	c, pal := ui.Current(), theme.Reader()
	readRed := reducedReader(a, pal, false)
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	a.AgentRuntime.Workflow.EnsureInit()
	sid, planKey := view.UiKey(), planSessionKey(view, "")
	plans := a.AgentRuntime.Workflow.Plans
	planSig := plans.SessionSignal(planKey)
	initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		initialOpen = isPlanDraftPhase(a, view, planKey)
	}
	initialReportOpen := false
	if st := plans.Get(planKey); st != nil {
		initialReportOpen = st.ReportExpanded
	}
	openSig, reportOpenSig, scrollSt := ui.NewSignal(initialOpen), ui.NewSignal(initialReportOpen), ui.NewScrollState()
	firstOpenWatch := true
	ui.Watch(openSig.Get, func(nowOpen, wasOpen bool) {
		if firstOpenWatch {
			firstOpenWatch = false
			return
		}
		if nowOpen && !wasOpen {
			scrollSt.ScrollTo(0, 0)
		}
	})
	firstReportWatch := true
	ui.Watch(reportOpenSig.Get, func(open, _ bool) {
		if firstReportWatch {
			firstReportWatch = false
			return
		}
		plans.SetReportExpanded(planKey, open)
	})
	firstDraftWatch := true
	ui.Watch(func() bool {
		_, _ = a.Signals.Watch(kit.DomainOverlays), planSig.Get()
		return isPlanDraftPhase(a, view, planKey)
	}, func(nowDraft, wasDraft bool) {
		if firstDraftWatch {
			firstDraftWatch = false
			return
		}
		if nowDraft && !wasDraft {
			if _, userSet := a.AgentRuntime.Workflow.TodoOpen[sid]; !userSet {
				openSig.Set(true)
			}
		}
	})
	readModel := func() (string, string) {
		if st := plans.Get(planKey); st != nil && st.Plan != nil && strings.TrimSpace(st.Plan.ModelName) != "" {
			return st.Plan.ProviderID, st.Plan.ModelName
		}
		tl := ExtractSessionTodoTimelineCached(a, view)
		return tl.ModelID, tl.ModelName
	}
	card := agentplan.Card(agentplan.Options{
		Key: "todo-card-" + sid, Floating: floating, Open: openSig, ReportOpen: reportOpenSig,
		ScrollState: scrollSt, LabelsFunc: func() agentplan.Labels { return buildAgentPlanLabels(readMsgs()) },
		Hooks: buildAgentPlanHooks(sid, readModel, readRed),
		Snapshot: func() agentplan.Snapshot {
			_, _, _ = a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays), planSig.Get()
			maxH := float32(0)
			if listMaxHFn != nil {
				maxH = listMaxHFn()
			}
			return buildAgentPlanSnapshot(a, view, ExtractSessionTodoTimelineCached(a, view), resolveTodoStepState(view), maxH, compactHint, readMsgs())
		},
		Callbacks: buildUnifiedPlanCallbacks(a, h, view, sid, planKey),
	})
	attachTodoEnterEffect(card, mst, ui.Untrack(readRed))
}

func buildUnifiedPlanCallbacks(a *state.App, h *Host, view *state.SessionView, sid, planKey string) agentplan.Callbacks {
	plans := a.AgentRuntime.Workflow.Plans
	ensurePlanLoaded := func() {
		if plans.Get(planKey) != nil {
			return
		}
		if pa := FindPendingPlanForSession(a, planKey); pa != nil && pa.PlanPayload != nil {
			_, mName := resolveTodoModelBrand(a, "")
			plans.LoadDraftFromPayload(planKey, pa.Req.ID, mName, "", pa.PlanPayload)
			return
		}
		if tl := ExtractSessionTodoTimelineCached(a, view); len(tl.Items) > 0 {
			plans.SyncTodos(planKey, tl.PlanTitle, tl.Items, tl.Report)
		}
	}
	resolvePendingReqID := func() string {
		if st := plans.Get(planKey); st != nil && strings.TrimSpace(st.RequestID) != "" {
			return st.RequestID
		}
		if pa := FindPendingPlanForSession(a, planKey); pa != nil {
			return pa.Req.ID
		}
		return ""
	}
	openRightPlanPanel := func() {
		if h.OpenPlanPanel == nil {
			return
		}
		reqID, title, planFile, md := resolvePendingReqID(), "", "", ""
		if st := plans.Get(planKey); st != nil && st.Plan != nil {
			title, planFile, md = st.Plan.DisplayGoal(), st.Plan.PlanFile, st.Plan.RenderMarkdown()
		} else if pa := FindPendingPlanForSession(a, planKey); pa != nil && pa.PlanPayload != nil {
			title, planFile, md = pa.PlanPayload.DisplayTitle(), pa.PlanPayload.File, pa.PlanPayload.Plan
		}
		h.OpenPlanPanel(planKey, reqID, title, planFile, md)
	}
	readUnfinished := func() (todoStepState, int) {
		unfinished := 0
		if st := plans.Get(planKey); st != nil && st.Plan != nil {
			for _, sp := range st.Plan.Steps {
				if !workflow.IsTodoSettled(sp.State) {
					unfinished++
				}
			}
			return resolveTodoStepState(view), unfinished
		}
		for _, it := range ExtractSessionTodosCached(a, view) {
			if !workflow.IsTodoSettled(it.Status) {
				unfinished++
			}
		}
		return resolveTodoStepState(view), unfinished
	}
	return agentplan.Callbacks{
		OnToggleOpen:  func(open bool) { a.AgentRuntime.Workflow.TodoOpen[sid] = open },
		OnEditStep:    func(stepID, newTitle string) { ensurePlanLoaded(); plans.RenameStep(planKey, stepID, newTitle) },
		OnReorderStep: func(fromIdx, toIdx int) { ensurePlanLoaded(); plans.ReorderStep(planKey, fromIdx, toIdx) },
		OnAddStep:     func(title string) { ensurePlanLoaded(); plans.AddStep(planKey, title) },
		OnDeleteStep:  func(stepID string) { ensurePlanLoaded(); plans.DeleteStep(planKey, stepID) },
		OnKeepPlanning: func() {
			ensurePlanLoaded()
			reqID, feedback := resolvePendingReqID(), ""
			if rev := a.AgentRuntime.Workflow.PlanReviews[reqID]; rev != nil {
				feedback = rev.CombineNotes()
			}
			if reply, ok := plans.BuildPlanReplyForKeepPlanning(planKey, feedback); ok && reqID != "" && h.ResolvePlanApproval != nil {
				h.ResolvePlanApproval(reqID, reply)
			}
		},
		OnApprove: func() {
			ensurePlanLoaded()
			reqID, note := resolvePendingReqID(), ""
			if rev := a.AgentRuntime.Workflow.PlanReviews[reqID]; rev != nil {
				note = rev.CommentNotes()
			}
			if reply, _, ok := plans.BuildPlanReplyForApprove(planKey, false, false, "", note); ok && reqID != "" && h.ResolvePlanApproval != nil {
				h.ResolvePlanApproval(reqID, reply)
			}
		},
		OnSelectStep: func(stepID string) { ensurePlanLoaded(); plans.SelectStep(planKey, stepID); openRightPlanPanel() },
		OnOpenReport: func() { ensurePlanLoaded(); plans.OpenReportView(planKey); openRightPlanPanel() },
		OnPause: func() {
			if plans.Get(planKey) != nil {
				plans.SetPhase(planKey, workflow.PhasePaused)
			}
			triggerTodoPause(a, h, view.Id)
		},
		OnResume: func() {
			if plans.Get(planKey) != nil {
				plans.SetPhase(planKey, workflow.PhaseRunning)
			}
			st, unfinished := readUnfinished()
			triggerTodoCarryOn(a, h, view.Id, st, unfinished, "")
		},
		OnRetryStep: func(stepID string) {
			if plans.Get(planKey) != nil {
				plans.UpdateStepState(planKey, stepID, workflow.TodoInProgress, "")
			}
			st, unfinished := readUnfinished()
			st.Failed = true
			triggerTodoCarryOn(a, h, view.Id, st, unfinished, "")
		},
		OnSkipStep: func(stepID string) {
			if plans.Get(planKey) != nil {
				plans.UpdateStepState(planKey, stepID, workflow.TodoSkipped, "")
			}
			triggerTodoSkipStep(a, h, view.Id, stepID)
		},
	}
}
