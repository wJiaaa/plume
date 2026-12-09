// todo_card.go 实现四落位严格互斥（Floating/Docked/Inline/Transcript）的待办清单卡片装配层，
// 委托 L2 agentplan.Card 常驻渲染与增量更新，彻底消除 todo_write 刷新时的整卡销毁重建。
package cards

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/agentplan"
	"plume/internal/ui/tokens/theme"
)

const (
	// TodoFloatMinColumnWidth 对话列宽达到 772px（320+32+420）时待办卡片右上角悬浮，窄于此宽度回落至输入框上方。
	TodoFloatMinColumnWidth float32 = 772
	todoCardFloatWidth      float32 = 320
	todoCardDockWidth       float32 = 280
	todoCardFloatTop        float32 = 12
	todoCardFloatRight      float32 = 16
	todoCardEnvGap          float32 = 12
	todoCardChromeHeight    float32 = 100
	todoCardListMaxHeight   float32 = 280
	todoCardTranscriptMaxH  float32 = 360
	todoCardListVHFraction  float32 = 0.38
	todoEnterOffsetY        float32 = 8
)

type todoCardMotionState struct {
	lastSID       string
	hadOpen       bool
	pendingAppear bool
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

// attachTodoEnterEffect 仅在同一会话从无待办变为有待办时播放纯 GPU Y(+8→0) + Opacity(0→1) 入场，
// 零 Scale、零离屏 clipMasker；切入已有待办会话或减少动态效果时直接进入稳态零开销。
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
	card.Style(
		ui.LiveOpacity(prog),
		ui.LivePose(func() s.Transform {
			k := prog.Get()
			if k >= 0.999 {
				return s.Transform{}
			}
			return s.Transform{Y: todoEnterOffsetY * (1 - k)}
		}),
	)
}

// HasOpenSessionTodos 报告指定会话是否存在尚未全部完结的待办清单。
func HasOpenSessionTodos(a *state.App, view *state.SessionView) bool {
	return workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// BuildFloatingTodoCard 在对话列宽 >= 772px 且环境卡片未并排停靠时渲染右上角待办浮卡（静态宽兼容入口）。
func BuildFloatingTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth, colHeight float32, p theme.Palette) {
	BuildFloatingTodoCardLive(a, h, view, func() float32 { return colWidth }, func() float32 { return colHeight }, p)
}

// BuildFloatingTodoCardLive 订阅主列实时响应式宽/高信号，经 ResolveTodoPlacement 与内联待办卡架构级严格互斥。
func BuildFloatingTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn, colHeightFn func() float32, p theme.Palette) {
	if a == nil {
		return
	}
	mst := &todoCardMotionState{}
	snapMemo := ui.NewMemo(func() todoFloatSnap {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainChat)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainLayout)
		envState := a.EnvCardStateFor(a.Overlays.RenderPane)
		docked := envState != nil && envState.DockedActive
		cw, ch := float32(0), float32(0)
		if colWidthFn != nil {
			cw = colWidthFn()
		}
		if colHeightFn != nil {
			ch = colHeightFn()
		}
		if ResolveTodoPlacement(a, docked, cw) != TodoPlacementFloating {
			return todoFloatSnap{}
		}
		sid := ""
		if view != nil {
			sid = view.UiKey()
		}
		todos := ExtractSessionTodosCached(a, view)
		if !workflow.HasOpenTodos(todos) {
			mst.recordEmpty(sid)
			return todoFloatSnap{}
		}
		mst.recordVisible(sid)
		envVisible, envH := false, float32(0)
		if envState != nil {
			envVisible, envH = envState.OverlayVisible, envState.LastCardHeight
		}
		return computeFloatingTodoGeom(envVisible, envH, sid, ch)
	})

	ui.Box().Key("todo-float-slot").Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(24),
	).PassThrough(true).Children(func() {
		ui.Show(func() bool { return snapMemo.Get().visible }, func() {
			posAnim := ui.Animation{Duration: theme.CardEnterDuration, Ease: anim.EasePlumeOut}
			reducedFn := func() bool { return a.ReduceMotion() }
			curTop := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().top }, posAnim, reducedFn)
			curRight := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().right }, posAnim, reducedFn)
			curW := anim.AnimateToOrJump(func() float32 { return snapMemo.Get().width }, posAnim, reducedFn)
			ui.Box().Key("todo-float-anchor").Style(
				s.Position(s.Absolute), s.ZIndex(24),
				s.Top(func() s.Length { return s.Px(curTop.Get()) }),
				s.Right(func() s.Length { return s.Px(curRight.Get()) }),
				s.Width(func() s.Length { return s.Px(curW.Get()) }),
			).Children(func() {
				buildTodoCardShell(a, h.orEmpty(), view, mst, true, true, func() float32 { return snapMemo.Get().listMaxH }, p)
			})
		})
	})
}

// BuildDockedTodoCard 在宽屏并排环境卡片下方同栏流式渲染待办卡片，避免悬浮遮挡左栏消息流。
func BuildDockedTodoCard(a *state.App, h *Host, view *state.SessionView, stageHeight float32, p theme.Palette) {
	if a == nil {
		return
	}
	mst := &todoCardMotionState{}
	listMaxH := clampTodoListMaxH(stageHeight, stageHeight*todoCardListVHFraction-todoCardChromeHeight)
	buildTodoSlot(a, h, view, mst, "todo-dock-slot", true, true,
		func() bool { return !a.Prefs.TodoInTranscript() },
		func() float32 { return listMaxH }, p)
}

// BuildInlineTodoCard 在对话列宽 < 772px 时于输入框上方紧凑渲染待办卡片（静态宽兼容入口）。
func BuildInlineTodoCard(a *state.App, h *Host, view *state.SessionView, colWidth float32, p theme.Palette) {
	BuildInlineTodoCardLive(a, h, view, func() float32 { return colWidth }, nil, p)
}

// BuildInlineTodoCardLive 订阅主列实时响应式宽信号，与右上角浮卡经 ResolveTodoPlacement 严格互斥，并在审批浮层弹出时自动避让。
func BuildInlineTodoCardLive(a *state.App, h *Host, view *state.SessionView, colWidthFn func() float32, suppressedFn func() bool, p theme.Palette) {
	if a == nil {
		return
	}
	mst := &todoCardMotionState{}
	winSize := ui.Current().Size()
	buildTodoSlot(a, h, view, mst, "todo-inline-slot", false, false,
		func() bool {
			_ = a.Signals.Watch(kit.DomainLayout)
			_ = a.Signals.Watch(kit.DomainOverlays)
			if suppressedFn != nil && suppressedFn() {
				return false
			}
			envState := a.EnvCardStateFor(a.Overlays.RenderPane)
			docked := envState != nil && envState.DockedActive
			cw := float32(0)
			if colWidthFn != nil {
				cw = colWidthFn()
			}
			return ResolveTodoPlacement(a, docked, cw) == TodoPlacementInline
		},
		func() float32 { return clampTodoListMaxH(winSize.Get().Height, todoCardListMaxHeight) }, p)
}

// BuildTranscriptTodoCard 在「会话末尾」模式下将待办清单直接嵌在消息流最下方（跟随正文列宽与滚动，无浮层阴影）。
func BuildTranscriptTodoCard(a *state.App, h *Host, view *state.SessionView, p theme.Palette) {
	if a == nil {
		return
	}
	mst := &todoCardMotionState{}
	buildTodoSlot(a, h, view, mst, "todo-transcript-slot", false, false,
		func() bool { return a.Prefs.TodoInTranscript() },
		func() float32 { return todoCardTranscriptMaxH }, p)
}

func buildTodoSlot(
	a *state.App,
	h *Host,
	view *state.SessionView,
	mst *todoCardMotionState,
	slotKey string,
	floating, compactHint bool,
	allowed func() bool,
	listMaxH func() float32,
	p theme.Palette,
) {
	visibleMemo := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainChat)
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
		ui.Show(visibleMemo, func() {
			buildTodoCardShell(a, h.orEmpty(), view, mst, floating, compactHint, listMaxH, p)
		})
	})
}

// buildTodoCardShell 挂载常驻 agentplan.Card，内部响应信号局部增量更新，彻底消除整卡销毁重建。
func buildTodoCardShell(
	a *state.App,
	h *Host,
	view *state.SessionView,
	mst *todoCardMotionState,
	floating, compactHint bool,
	listMaxHFn func() float32,
	p theme.Palette,
) {
	if view == nil {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	sid := view.UiKey()
	initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		initialOpen = true
	}
	openSig := ui.NewSignal(initialOpen)
	scrollSt := ui.NewScrollState()
	c := ui.Current()
	m := locales.In(c.Locale())

	readModel := func() (string, string) {
		tl := ExtractSessionTodoTimelineCached(a, view)
		return tl.ModelID, tl.ModelName
	}

	readUnfinished := func() (todoStepState, int) {
		todos := ExtractSessionTodosCached(a, view)
		unfinished := 0
		for _, it := range todos {
			if !workflow.IsTodoSettled(it.Status) {
				unfinished++
			}
		}
		return resolveTodoStepState(view), unfinished
	}

	card := agentplan.Card(p, agentplan.Options{
		Key:         "todo-card-" + sid,
		Floating:    floating,
		Open:        openSig,
		ScrollState: scrollSt,
		Reduced:     a.ReduceMotion,
		Labels:      buildAgentPlanLabels(m),
		Hooks:       buildAgentPlanHooks(sid, readModel, func() bool { return p.Reduced || a.ReduceMotion() }),
		Snapshot: func() agentplan.Snapshot {
			_ = a.Signals.Watch(kit.DomainChat)
			_ = a.Signals.Watch(kit.DomainOverlays)
			tl := ExtractSessionTodoTimelineCached(a, view)
			st := resolveTodoStepState(view)
			maxH := float32(0)
			if listMaxHFn != nil {
				maxH = listMaxHFn()
			}
			return buildAgentPlanSnapshot(a, view, tl, st, maxH, compactHint, m)
		},
		Callbacks: agentplan.Callbacks{
			OnToggleOpen: func(open bool) {
				a.AgentRuntime.Workflow.TodoOpen[sid] = open
			},
			OnPause: func() {
				triggerTodoPause(a, h, view.Id)
			},
			OnResume: func() {
				st, unfinished := readUnfinished()
				triggerTodoCarryOn(a, h, view.Id, st, unfinished, "")
			},
			OnRetryStep: func(_ string) {
				st, unfinished := readUnfinished()
				st.Failed = true
				triggerTodoCarryOn(a, h, view.Id, st, unfinished, "")
			},
			OnSkipStep: func(stepID string) {
				triggerTodoSkipStep(a, h, view.Id, stepID)
			},
		},
	})
	attachTodoEnterEffect(card, mst, a.ReduceMotion())
}

// TodoPlacement 枚举待办清单卡的唯一合法落位，架构层保证同屏严格互斥（至多显示 1 张）。
type TodoPlacement uint8

const (
	TodoPlacementNone TodoPlacement = iota
	TodoPlacementTranscript
	TodoPlacementDocked
	TodoPlacementFloating
	TodoPlacementInline
)

// ResolveTodoPlacement 按偏好设置、环境停靠态与实时主列宽唯一判定待办卡归属位。
func ResolveTodoPlacement(a *state.App, envDocked bool, colWidth float32) TodoPlacement {
	if a == nil {
		return TodoPlacementNone
	}
	if a.Prefs.TodoInTranscript() {
		return TodoPlacementTranscript
	}
	if envDocked {
		return TodoPlacementDocked
	}
	if colWidth >= TodoFloatMinColumnWidth {
		return TodoPlacementFloating
	}
	if colWidth > 0 {
		return TodoPlacementInline
	}
	return TodoPlacementNone
}

type todoFloatSnap struct {
	visible  bool
	sid      string
	top      float32
	right    float32
	width    float32
	listMaxH float32
}

func clampTodoListMaxH(viewportH, availH float32) float32 {
	capH := todoCardListMaxHeight
	if viewportH > 0 {
		capH = min(capH, max(float32(88), viewportH*todoCardListVHFraction))
		if availH > 0 {
			capH = min(capH, max(float32(88), availH))
		}
	}
	return capH
}

func computeFloatingTodoGeom(envVisible bool, envH float32, sid string, colHeight float32) todoFloatSnap {
	targetW, targetRight, targetTop := todoCardFloatWidth, todoCardFloatRight, todoCardFloatTop
	listMaxH := clampTodoListMaxH(colHeight, colHeight-targetTop-todoCardChromeHeight-16)
	if envVisible {
		if envH <= 0 {
			envH = 210
		}
		belowTop := todoCardFloatTop + envH + todoCardEnvGap
		availBelow := colHeight - belowTop - todoCardFloatTop
		if colHeight > 0 && availBelow < 164 {
			targetW, targetRight, targetTop = 260, todoCardFloatTop+todoCardDockWidth+10, todoCardFloatTop
			listMaxH = clampTodoListMaxH(colHeight, colHeight-todoCardChromeHeight-24)
		} else {
			targetW, targetRight, targetTop = todoCardDockWidth, todoCardFloatTop, belowTop
			if colHeight > 0 {
				listMaxH = clampTodoListMaxH(colHeight, availBelow-todoCardChromeHeight-8)
			}
		}
	}
	return todoFloatSnap{visible: true, sid: sid, top: targetTop, right: targetRight, width: targetW, listMaxH: listMaxH}
}
