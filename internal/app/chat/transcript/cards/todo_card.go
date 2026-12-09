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

// HasActiveUnifiedPlan 报告指定会话是否存在活跃的统一计划（Draft/Reviewing/Running/Paused/Done）。
func HasActiveUnifiedPlan(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil {
		return false
	}
	key := planSessionKey(view, sid)
	if FindPendingPlanForSession(a, key) != nil {
		return true
	}
	if plans := a.AgentRuntime.Workflow.Plans; plans != nil && key != "" {
		st := plans.Get(key)
		return st != nil && st.Plan != nil && len(st.Plan.Steps) > 0
	}
	return false
}

// ShouldEmbedPlanInTranscript 仅在 Draft/Reviewing 草案审核、Done 带完成报告或用户显式偏好会话末尾模式时在对话流挂载计划卡；
// 常规执行/暂停/收起态计划卡回归底部输入框正上方专属停靠区。
func ShouldEmbedPlanInTranscript(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil || view == nil {
		return false
	}
	key := planSessionKey(view, sid)
	if FindPendingPlanForSession(a, key) != nil {
		return true
	}
	if plans := a.AgentRuntime.Workflow.Plans; plans != nil && key != "" {
		if st := plans.Get(key); st != nil && st.Plan != nil && len(st.Plan.Steps) > 0 {
			ph := st.Plan.Phase
			hasReport := ph == workflow.PhaseDone && st.Plan.Report != nil
			return ph == workflow.PhaseDraft || ph == workflow.PhaseReviewing || hasReport || a.Prefs.TodoInTranscript()
		}
	}
	return a.Prefs.TodoInTranscript() && workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// HasVisiblePlanCard 报告会话是否已在对话流或输入框正上方专属停靠区展示统一计划卡片（用于隐藏重复未完成提示行）。
func HasVisiblePlanCard(a *state.App, view *state.SessionView, sid string) bool {
	return ShouldEmbedPlanInTranscript(a, view, sid) || HasDockedComposerPlan(a, view, sid)
}

func BuildFloatingTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn, colHeightFn func() float32) {
	if a == nil {
		return
	}
	pal, renderPane, mst := theme.Reader(), a.Overlays.RenderPane, &todoCardMotionState{}
	readRed := reducedReader(a, pal, false)
	a.AgentRuntime.Workflow.EnsureInit()
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planSessionKey(view, ""))
	snapMemo := ui.NewMemo(func() statewf.TodoFloatGeom {
		_, _, _, _, _ = a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainLayout), planSig.Get()
		envState, cw, ch := a.EnvCardStateFor(renderPane), float32(0), float32(0)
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
				buildTodoCardShell(a, h.orEmpty(), view, mst, true, true, false, func() float32 { return snapMemo.Get().ListMaxH })
			})
		})
	})
}

func BuildDockedTodoCard(a *state.App, h *Host, view *state.SessionView, stageHeight float32) {
	if a == nil {
		return
	}
	listMaxH := statewf.ClampTodoListMaxH(stageHeight, stageHeight*statewf.TodoCardListVHFraction-statewf.TodoCardChromeHeight)
	allow := func() bool { return !HasActiveUnifiedPlan(a, view, "") && !a.Prefs.TodoInTranscript() }
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-dock-slot", true, true, false, allow, func() float32 { return listMaxH })
}
func BuildInlineTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn func() float32, suppressedFn func() bool) {
	if a == nil {
		return
	}
	renderPane, winSize := a.Overlays.RenderPane, ui.Current().Size()
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-inline-slot", false, false, false, func() bool {
		_, _ = a.Signals.Watch(kit.DomainLayout), a.Signals.Watch(kit.DomainOverlays)
		if HasActiveUnifiedPlan(a, view, "") || (suppressedFn != nil && suppressedFn()) {
			return false
		}
		envState, cw := a.EnvCardStateFor(renderPane), float32(0)
		if colWidthFn != nil {
			cw = colWidthFn()
		}
		return ResolveTodoPlacement(a, envState != nil && envState.DockedActive, cw) == TodoPlacementInline
	}, func() float32 { return statewf.ClampTodoListMaxH(winSize.Get().Height, statewf.TodoCardListMaxHeight) })
}

// BuildDockedComposerPlanLive 在底部输入框正上方专属停靠区常驻渲染执行/暂停/收起态统一计划卡片（默认收起，与对话流 Draft/Report 严格互斥）。
func BuildDockedComposerPlanLive(a *state.App, h *Host, view *state.SessionView) {
	if a == nil || view == nil {
		return
	}
	winSize := ui.Current().Size()
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-composer-dock-slot", false, false, true, func() bool {
		return HasDockedComposerPlan(a, view, planSessionKey(view, ""))
	}, func() float32 { return statewf.ClampTodoListMaxH(winSize.Get().Height, statewf.TodoCardListMaxHeight) })
}

// BuildTranscriptTodoCard 在对话流上下文区常驻渲染 Draft/Reviewing 草案、Done 完成报告或用户偏好嵌入的计划卡片。
func BuildTranscriptTodoCard(a *state.App, h *Host, view *state.SessionView) {
	if a == nil || view == nil {
		return
	}
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-transcript-slot", false, false, true, func() bool {
		return ShouldEmbedPlanInTranscript(a, view, planSessionKey(view, ""))
	}, func() float32 { return todoCardTranscriptMaxH })
}

func buildTodoSlot(
	a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState,
	slotKey string, floating, compactHint, unified bool, allowed func() bool, listMaxH func() float32,
) {
	a.AgentRuntime.Workflow.EnsureInit()
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planSessionKey(view, ""))
	visibleMemo := ui.NewMemo(func() bool {
		_, _, _ = a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainChat), planSig.Get()
		if unified {
			_ = a.Signals.Watch(kit.DomainOverlays)
		}
		sid := ""
		if view != nil {
			sid = view.UiKey()
		}
		if !allowed() || (!unified && !workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))) {
			mst.recordEmpty(sid)
			return false
		}
		mst.recordVisible(sid)
		return true
	})
	ui.Box().Key(slotKey).Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Show(visibleMemo, func() { buildTodoCardShell(a, h.orEmpty(), view, mst, floating, compactHint, unified, listMaxH) })
	})
}

// shouldDefaultOpenPlan 在 Draft/Reviewing 草案审核或 Done 带结构化完成报告时返回 true，驱动外层默认展开。
func shouldDefaultOpenPlan(a *state.App, view *state.SessionView, planKey string) bool {
	if isPlanDraftPhase(a, view, planKey) {
		return true
	}
	st := a.AgentRuntime.Workflow.Plans.Get(planKey)
	return st != nil && st.Plan != nil && st.Plan.Phase == workflow.PhaseDone && st.Plan.Report != nil
}

// buildTodoCardShell 挂载常驻 agentplan.Card，内部响应 Runtime.Plans 与会话信号局部增量更新，彻底消除整卡销毁重建。
func buildTodoCardShell(a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState, floating, compactHint, unified bool, listMaxHFn func() float32) {
	if view == nil {
		return
	}
	c, pal := ui.Current(), theme.Reader()
	sid, planKey := view.UiKey(), planSessionKey(view, "")
	readRed, readMsgs := reducedReader(a, pal, false), func() locales.Messages { return locales.In(c.Locale()) }
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans
	planSig := plans.SessionSignal(planKey)
	initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		initialOpen = shouldDefaultOpenPlan(a, view, planKey)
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
		return shouldDefaultOpenPlan(a, view, planKey)
	}, func(nowOpen, wasOpen bool) {
		if firstDraftWatch {
			firstDraftWatch = false
			return
		}
		if nowOpen && !wasOpen {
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
		Callbacks: buildUnifiedPlanCallbacks(a, h, view, sid, planKey, unified),
	})
	attachTodoEnterEffect(card, mst, ui.Untrack(readRed))
}

func buildUnifiedPlanCallbacks(a *state.App, h *Host, view *state.SessionView, sid, planKey string, unified bool) agentplan.Callbacks {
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
		if st := plans.Get(planKey); st != nil && st.Plan != nil {
			unfinished := 0
			for _, sp := range st.Plan.Steps {
				if !workflow.IsTodoSettled(sp.State) {
					unfinished++
				}
			}
			return resolveTodoStepState(view), unfinished
		}
		return resolveTodoStepState(view), CountIncompleteTodos(view)
	}
	var onSelectStep func(stepID string)
	if unified {
		// 仅统一计划槽位联动右侧详情面板；旧式纯 todo_write 槽位以 !HasActiveUnifiedPlan 为挂载条件，
		// 绝不可在点击展开子项时凭空 SyncTodos 创建 UnifiedPlan 导致当前卡片瞬间卸载销毁。
		onSelectStep = func(stepID string) { ensurePlanLoaded(); plans.SelectStep(planKey, stepID); openRightPlanPanel() }
	}
	return agentplan.Callbacks{
		OnToggleOpen:  func(open bool) { a.AgentRuntime.Workflow.TodoOpen[sid] = open },
		OnEditStep:    func(stepID, newTitle string) { ensurePlanLoaded(); plans.RenameStep(planKey, stepID, newTitle) },
		OnReorderStep: func(fromIdx, toIdx int) { ensurePlanLoaded(); plans.ReorderStep(planKey, fromIdx, toIdx) },
		OnAddStep:     func(title string) { ensurePlanLoaded(); plans.AddStep(planKey, title) },
		OnDeleteStep:  func(stepID string) { ensurePlanLoaded(); plans.DeleteStep(planKey, stepID) },
		OnSelectStep:  onSelectStep,
		OnOpenReport:  func() { ensurePlanLoaded(); plans.OpenReportView(planKey); openRightPlanPanel() },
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
		OnPause: func() { plans.SetPhase(planKey, workflow.PhasePaused); triggerTodoPause(a, h, view.Id) },
		OnResume: func() {
			plans.SetPhase(planKey, workflow.PhaseRunning)
			st, n := readUnfinished()
			triggerTodoCarryOn(a, h, view.Id, st, n, "")
		},
		OnRetryStep: func(stepID string) {
			plans.UpdateStepState(planKey, stepID, workflow.TodoInProgress, "")
			st, n := readUnfinished()
			st.Failed = true
			triggerTodoCarryOn(a, h, view.Id, st, n, "")
		},
		OnSkipStep: func(stepID string) {
			plans.UpdateStepState(planKey, stepID, workflow.TodoSkipped, "")
			triggerTodoSkipStep(a, h, view.Id, stepID)
		},
	}
}
