// todo_card.go 实现统一计划与待办清单的严格互斥落位装配层，委托 L2 agentplan.Card 常驻渲染、
// 同实例原地无缝变形（Draft ↔ Reviewing ↔ Running ↔ Paused），全部完成后自动平滑退场消失且不联动右侧计划栏。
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

// isUnifiedPlanDone 报告统一计划是否已全部完结（PhaseDone 或非 Draft/Reviewing 态且全部步骤均已 settled）。
func isUnifiedPlanDone(st *statewf.SessionPlanState) bool {
	if st == nil || st.Plan == nil || len(st.Plan.Steps) == 0 {
		return false
	}
	ph := st.Plan.Phase
	if ph == workflow.PhaseDraft || ph == workflow.PhaseReviewing {
		return false
	}
	if ph == workflow.PhaseDone {
		return true
	}
	for _, sp := range st.Plan.Steps {
		if !workflow.IsTodoSettled(sp.State) {
			return false
		}
	}
	return true
}

// ShouldEmbedPlanInTranscript 仅在 Draft/Reviewing 草案审核或用户显式偏好会话末尾模式且计划未完成时在对话流挂载计划卡；
// 计划进入 PhaseDone 全部完成后自动消失不再常驻；常规执行/暂停/收起态计划卡回归底部输入框正上方专属停靠区。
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
			if isUnifiedPlanDone(st) {
				return false
			}
			ph := st.Plan.Phase
			return ph == workflow.PhaseDraft || ph == workflow.PhaseReviewing || a.Prefs.TodoInTranscript()
		}
	}
	return a.Prefs.TodoInTranscript() && workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// HasVisiblePlanCard 报告会话是否已在对话流、宽屏右上角栏或输入框正上方停靠区展示统一计划卡片（用于隐藏重复未完成提示行）。
func HasVisiblePlanCard(a *state.App, view *state.SessionView, sid string) bool {
	if ShouldEmbedPlanInTranscript(a, view, sid) || HasDockedComposerPlan(a, view, sid) {
		return true
	}
	if a != nil {
		if envState := a.EnvCardStateFor(a.Overlays.RenderPane); envState != nil && envState.RightPlanDocked && HasRightDockedPlan(a, view, sid) {
			return true
		}
	}
	return false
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
		watchAppDomains(a, kit.DomainSettings, kit.DomainChat, kit.DomainOverlays, kit.DomainLayout)
		_ = planSig.Get()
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
				buildTodoCardShell(a, h.orEmpty(), view, mst, nil, true, true, func() float32 { return snapMemo.Get().ListMaxH })
			})
		})
	})
}

func BuildDockedTodoCard(a *state.App, h *Host, view *state.SessionView, stageHeight float32) {
	BuildDockedTodoCardLive(a, h, view, func() float32 { return stageHeight }, func() bool { return true })
}

// BuildDockedTodoCardLive 在宽屏右侧独立栏（环境卡片正下方）渲染执行/暂停态统一计划或旧待办清单，
// 支持实时响应环境卡展开/收起高度协调并可一键收起成紧凑摘要条。
func BuildDockedTodoCardLive(a *state.App, h *Host, view *state.SessionView, stageHeightFn func() float32, envOpenFn func() bool) {
	if a == nil {
		return
	}
	allow := func() bool { return HasRightDockedPlan(a, view, "") }
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-dock-slot", true, true, true, allow, func() float32 {
		sh := float32(0)
		if stageHeightFn != nil {
			sh = stageHeightFn()
		}
		frac := statewf.TodoCardListVHFraction
		if envOpenFn != nil && !envOpenFn() {
			frac = 0.56
		}
		return statewf.ClampTodoListMaxH(sh, sh*frac-statewf.TodoCardChromeHeight)
	})
}

func BuildInlineTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn func() float32, suppressedFn func() bool) {
	if a == nil {
		return
	}
	renderPane, winSize := a.Overlays.RenderPane, ui.Current().Size()
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-inline-slot", false, false, false, func() bool {
		_, _ = a.Signals.Watch(kit.DomainLayout), a.Signals.Watch(kit.DomainOverlays)
		envState := a.EnvCardStateFor(renderPane)
		if envState != nil {
			_ = envState.Version()
			if envState.RightPlanDocked {
				return false
			}
		}
		if HasActiveUnifiedPlan(a, view, "") || (suppressedFn != nil && suppressedFn()) {
			return false
		}
		cw := float32(0)
		if colWidthFn != nil {
			cw = colWidthFn()
		}
		return ResolveTodoPlacement(a, envState != nil && envState.DockedActive, cw) == TodoPlacementInline
	}, func() float32 { return statewf.ClampTodoListMaxH(winSize.Get().Height, statewf.TodoCardListMaxHeight) })
}

// BuildDockedComposerPlanLive 在底部输入框正上方专属停靠区常驻渲染执行/暂停/收起态统一计划卡片（完成后自动平滑消失）。
// 宽屏右侧独立栏承接计划卡时单帧让位，缩窄或打开右侧面板后无缝回落至此停靠区。
func BuildDockedComposerPlanLive(a *state.App, h *Host, view *state.SessionView) {
	if a == nil || view == nil {
		return
	}
	renderPane, winSize := a.Overlays.RenderPane, ui.Current().Size()
	buildTodoSlot(a, h, view, &todoCardMotionState{}, "todo-composer-dock-slot", false, false, true, func() bool {
		_ = a.Signals.Watch(kit.DomainLayout)
		envState := a.EnvCardStateFor(renderPane)
		if envState != nil {
			_ = envState.Version()
			if envState.RightPlanDocked {
				return false
			}
		}
		prev := a.Overlays.RenderPane
		a.Overlays.RenderPane = renderPane
		ok := HasDockedComposerPlan(a, view, planSessionKey(view, ""))
		a.Overlays.RenderPane = prev
		return ok
	}, func() float32 { return statewf.ClampTodoListMaxH(winSize.Get().Height, statewf.TodoCardListMaxHeight) })
}

// BuildTranscriptTodoCard 在对话流上下文区常驻渲染 Draft/Reviewing 草案或用户偏好嵌入的未完成计划卡片（完成后自动平滑消失）。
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
	pal := theme.Reader()
	readRed := reducedReader(a, pal, false)
	a.AgentRuntime.Workflow.EnsureInit()
	planSig := a.AgentRuntime.Workflow.Plans.SessionSignal(planSessionKey(view, ""))
	visibleMemo := ui.NewMemo(func() bool {
		watchAppDomains(a, kit.DomainSettings, kit.DomainChat)
		_ = planSig.Get()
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

	exitSpec := ui.Animation{Duration: theme.CardEnterDuration, Ease: anim.EasePlumeOut, NonMotion: true}
	initVis := float32(0)
	if ui.Untrack(visibleMemo.Get) {
		initVis = 1
	}
	exitProg := ui.NewAnimated(initVis, exitSpec)
	firstVis := true
	ui.Watch(visibleMemo.Get, func(nowVis, _ bool) {
		if firstVis {
			firstVis = false
			return
		}
		if nowVis {
			exitProg.Jump(1)
			return
		}
		// 若仅是切换展示槽位（如偏好切换或 Draft→Running 移至停靠区）或启用减弱动效，则单帧瞬切卸载避免双卡重影；
		// 仅当计划全部完结彻底消失时播放平滑退场动画，结束后卸载整个槽位确保 dockH 彻底归 0。
		relocated := ui.Untrack(func() bool {
			return HasVisiblePlanCard(a, view, "") || HasOpenSessionTodos(a, view)
		})
		if relocated || readRed() {
			exitProg.Jump(0)
			return
		}
		exitProg.Animate(0, exitSpec)
	})

	mountedMemo := ui.NewMemo(func() bool {
		return visibleMemo.Get() || exitProg.Get() > 0.005
	})
	ui.Show(mountedMemo, func() {
		clip := ui.Box().Key(slotKey).Style(s.Width(s.Fill), s.Shrink(0))
		var innerSize ui.Reader[ui.Size]
		clip.Children(func() {
			inner := ui.Box().Key(slotKey+"-inner").Style(
				s.Width(s.Fill), s.Shrink(0),
				s.When(func() bool { return exitProg.Get() < 0.998 },
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				),
			).IgnoreInput(func() bool { return !visibleMemo.Get() })
			innerSize = inner.Size()
			inner.Children(func() {
				buildTodoCardShell(a, h.orEmpty(), view, mst, visibleMemo, floating, compactHint, listMaxH)
			})
		})
		clip.Style(s.Dynamic(func() s.Attr {
			g := exitProg.Get()
			if g >= 0.998 {
				return s.Attr{}
			}
			return s.Of(
				s.Overflow(s.ClipY),
				s.Height(max(float32(0), g*innerSize.Get().Height)),
				s.Opacity(min(float32(1), g*1.25)),
			)
		}))
	})
}

// shouldDefaultOpenPlan 仅在 Draft/Reviewing 草案审核态返回 true，驱动外层默认展开。
func shouldDefaultOpenPlan(a *state.App, view *state.SessionView, planKey string) bool {
	return isPlanDraftPhase(a, view, planKey)
}

// buildTodoCardShell 挂载常驻 agentplan.Card，内部响应 Runtime.Plans 与会话信号局部增量更新，彻底消除整卡销毁重建。
func buildTodoCardShell(
	a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState,
	visibleMemo *ui.Memo[bool], floating, compactHint bool, listMaxHFn func() float32,
) {
	if view == nil {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	sid := view.UiKey()
	planKey := planSessionKey(view, "")
	readRed := reducedReader(a, pal, false)
	readMsgs := localeMsgsReader(c, locales.Messages{})
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans
	planSig := plans.SessionSignal(planKey)
	initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		initialOpen = true
	}
	openSig := ui.NewSignal(initialOpen)
	scrollSt := ui.NewScrollState()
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
	var lastActiveSnap agentplan.Snapshot
	hasLastActiveSnap := false
	card := agentplan.Card(agentplan.Options{
		Key:         "todo-card-" + sid,
		Floating:    floating,
		Open:        openSig,
		ScrollState: scrollSt,
		Labels:      func() agentplan.Labels { return buildAgentPlanLabels(readMsgs()) },
		Hooks:       buildAgentPlanHooks(sid, readModel, readRed),
		Snapshot: func() agentplan.Snapshot {
			watchAppDomains(a, kit.DomainChat, kit.DomainOverlays)
			_ = planSig.Get()
			if visibleMemo != nil && !visibleMemo.Get() && hasLastActiveSnap {
				return lastActiveSnap
			}
			maxH := float32(0)
			if listMaxHFn != nil {
				maxH = listMaxHFn()
			}
			sn := buildAgentPlanSnapshot(a, view, ExtractSessionTodoTimelineCached(a, view), resolveTodoStepState(view), maxH, compactHint, readMsgs())
			if sn.Status != agentplan.StatusCompleted {
				lastActiveSnap = sn
				hasLastActiveSnap = true
			}
			return sn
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
	openDetail := func(stepID string) {
		tl := ExtractSessionTodoTimelineCached(a, view)
		ensurePlanLoaded()
		if stepID == "" {
			if st := plans.Get(planKey); st != nil && st.Plan != nil {
				stepID = pickDefaultDetailStepID(st.Plan.Steps)
			} else if len(tl.Items) > 0 {
				stepID = pickDefaultDetailTodoID(tl.Items)
			}
		}
		if stepID != "" {
			plans.SelectStep(planKey, stepID)
		}
		if h.OpenPlanPanel == nil {
			return
		}
		reqID := resolvePendingReqID()
		title, md := "", ""
		if st := plans.Get(planKey); st != nil && st.Plan != nil {
			title = strings.TrimSpace(st.Plan.Title)
			md = st.Plan.RenderMarkdown()
		}
		h.OpenPlanPanel(planKey, reqID, title, "", md)
	}
	return agentplan.Callbacks{
		OnToggleOpen: func(open bool) { a.AgentRuntime.Workflow.TodoOpen[sid] = open },
		OnSelectStep: func(stepID string) {
			ensurePlanLoaded()
			if stepID != "" {
				plans.SelectStep(planKey, stepID)
			}
			// Draft 草案态点击步骤标题用于原地编辑改名，不自动抢焦弹出右侧面板（可点顶栏「详情」打开）；
			// 非 Draft 执行态无原地编辑，主动点击任意步骤直接打开右侧 panel/plan 定位该步骤详情。
			if !isPlanDraftPhase(a, view, planKey) {
				openDetail(stepID)
			}
		},
		OnOpenDetail: func() { openDetail("") },
		OnEditStep: func(stepID, newTitle string) {
			ensurePlanLoaded()
			plans.RenameStep(planKey, stepID, newTitle)
		},
		OnReorderStep: func(fromIdx, toIdx int) {
			ensurePlanLoaded()
			plans.ReorderStep(planKey, fromIdx, toIdx)
		},
		OnAddStep: func(title string) {
			ensurePlanLoaded()
			plans.AddStep(planKey, title)
		},
		OnDeleteStep: func(stepID string) {
			ensurePlanLoaded()
			plans.DeleteStep(planKey, stepID)
		},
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

func pickDefaultDetailStepID(steps []workflow.PlanStep) string {
	var firstFailed, lastDone string
	for _, sp := range steps {
		switch sp.State {
		case workflow.TodoInProgress:
			return sp.ID
		case workflow.TodoFailed:
			if firstFailed == "" {
				firstFailed = sp.ID
			}
		case workflow.TodoCompleted:
			lastDone = sp.ID
		}
	}
	if firstFailed != "" {
		return firstFailed
	}
	if lastDone != "" {
		return lastDone
	}
	if len(steps) > 0 {
		return steps[0].ID
	}
	return ""
}

func pickDefaultDetailTodoID(items []workflow.TodoItem) string {
	var firstFailed, lastDone string
	for _, it := range items {
		switch it.Status {
		case workflow.TodoInProgress:
			return it.ID
		case workflow.TodoFailed:
			if firstFailed == "" {
				firstFailed = it.ID
			}
		case workflow.TodoCompleted:
			lastDone = it.ID
		}
	}
	if firstFailed != "" {
		return firstFailed
	}
	if lastDone != "" {
		return lastDone
	}
	if len(items) > 0 {
		return items[0].ID
	}
	return ""
}
