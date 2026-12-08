// todo_card.go 实现 772px 响应式待办清单浮卡（对齐 Electron todo 插件：材质/定位、弹出与位置动画、36px 动态标题栏与单行渐隐跑马灯）。
package cards

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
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
	todoCardHeadHeight      float32 = 36
	todoCardListMaxHeight   float32 = 280
	todoCardTranscriptMaxH  float32 = 360
	todoCardListVHFraction  float32 = 0.38
	todoActionHoverDelay            = 1000 * time.Millisecond
)

// HasOpenSessionTodos 报告指定会话是否存在尚未全部完成的待办清单。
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
				buildTodoCardShell(a, h.orEmpty(), view, mst, true, func() float32 { return snapMemo.Get().listMaxH }, 1, 0, p)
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
	listMaxH := clampTodoListMaxH(stageHeight, stageHeight*todoCardListVHFraction-todoCardHeadHeight)
	buildTodoSlot(a, h, view, mst, "todo-dock-slot", true, 1, 0,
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
	buildTodoSlot(a, h, view, mst, "todo-inline-slot", false, 0.5, 1,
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
	buildTodoSlot(a, h, view, mst, "todo-transcript-slot", false, 0.5, 1,
		func() bool { return a.Prefs.TodoInTranscript() },
		func() float32 { return todoCardTranscriptMaxH }, p)
}

func buildTodoSlot(a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState, slotKey string, floating bool, originX, originY float32, allowed func() bool, listMaxH func() float32, p theme.Palette) {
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
			buildTodoCardShell(a, h.orEmpty(), view, mst, floating, listMaxH, originX, originY, p)
		})
	})
}

func buildTodoCardShell(a *state.App, h *Host, view *state.SessionView, mst *todoCardMotionState, floating bool, listMaxHFn func() float32, originX, originY float32, p theme.Palette) {
	if view == nil {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	sid := view.UiKey()
	initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		initialOpen = true // 默认展开
	}
	openSig := ui.NewSignal(initialOpen)
	scrollSt := ui.NewScrollState()

	borderCol := p.LineSoft
	if floating {
		borderCol = p.LineFloat
	}
	card := ui.Column().Key("todo-card-"+sid).Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Float),
		s.BorderWidth(1), s.BorderColor(borderCol), s.Overflow(s.Clip),
	)
	if floating {
		p.ApplyPopoverShadow(card)
	}
	attachTodoEnterEffect(card, mst, a.ReduceMotion(), originX, originY)

	contentKeyFn := func() todoContentKey {
		_ = a.Signals.Watch(kit.DomainChat)
		_ = a.Signals.Watch(kit.DomainOverlays)
		todos := ExtractSessionTodosCached(a, view)
		st := resolveTodoStepState(view)
		hasActive := false
		for i := range todos {
			if todos[i].Status == workflow.TodoInProgress {
				hasActive = true
				break
			}
		}
		hasAction := hasActive && !st.Blocked && (st.Running || st.Failed || !HasBlockingBackgroundWork(a, view.Id))
		return todoContentKey{
			sid:       sid,
			todoSig:   todoCacheSignature(a, sid),
			step:      st,
			hasAction: hasAction,
			listMaxH:  listMaxHFn(),
		}
	}

	card.Children(func() {
		ui.DynamicOn(contentKeyFn, func(ck todoContentKey) {
			todos := ExtractSessionTodosCached(a, view)
			if !workflow.HasOpenTodos(todos) {
				return
			}
			buildTodoCardBody(a, h, view, sid, todos, ck.step, ck.hasAction, ck.listMaxH, openSig, scrollSt, p)
		})
	})
}

func buildTodoCardBody(a *state.App, h *Host, view *state.SessionView, sid string, todos []workflow.TodoItem, st todoStepState, hasAction bool, listMaxH float32, openSig *ui.Signal[bool], scrollSt *ui.ScrollState, p theme.Palette) {
	doneCount := 0
	var activeItem *workflow.TodoItem
	for i := range todos {
		switch todos[i].Status {
		case workflow.TodoCompleted:
			doneCount++
		case workflow.TodoInProgress:
			if activeItem == nil {
				activeItem = &todos[i]
			}
		}
	}
	unfinished := len(todos) - doneCount
	pendingCount := unfinished
	if activeItem != nil {
		pendingCount--
	}

	c := ui.Current()
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion()
	act := resolveTodoAction(st, m)
	headline := formatTodoHeadline(activeItem, st, m)
	countLabel := fmt.Sprintf("%d/%d", doneCount, len(todos))
	toggleLabelFn := func() string {
		lbl := headline + " " + countLabel
		if !openSig.Get() && pendingCount > 0 {
			lbl += " · " + m.TodoPendingCount(pendingCount)
		}
		return lbl
	}

	buildTodoCardHead(a, h, sid, view.Id, headline, countLabel, toggleLabelFn, openSig, hasAction, unfinished, act, st, reduced, p)

	anim.PlumeCollapseDynamic("todo-body-"+sid, openSig, a.ReduceMotion, func() {
		ui.Box().Style(s.Width(s.Fill)).Children(func() {
			layout.NativeScroll(p, "todo-list-scroll-"+sid, scrollSt, layout.NativeScrollOptions{
				MaxHeight:   listMaxH,
				GuardNested: true,
				Reduced:     reduced,
				TopInset:    2,
				BottomInset: 2,
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(2, 12, 10, 12), s.Gap(2)).Children(func() {
					for idx, item := range todos {
						buildTodoItemRow(a, h, c, sid, view.Id, idx, item, st, act, hasAction, unfinished, reduced, p, m)
					}
				})
			})
		})
	})
}

func buildTodoItemRow(a *state.App, h *Host, c *ui.Context, sid, sessionID string, idx int, it workflow.TodoItem, st todoStepState, act todoActionSpec, hasAction bool, unfinished int, reduced bool, p theme.Palette, m locales.Messages) {
	isActive := it.Status == workflow.TodoInProgress
	hoveredSig := ui.NewSignal(false)
	showActSig := ui.NewSignal(false)
	var cancelHover func()
	stopHover := func() {
		if cancelHover != nil {
			cancelHover()
			cancelHover = nil
		}
	}
	ui.OnCleanup(stopHover)

	row := ui.Row().Key(fmt.Sprintf("todo-row-%s-%d", sid, idx)).Style(
		s.Width(s.Fill), s.Padding(5, 8, 5, 4), s.Gap(10), s.Radius(p.RSM), s.Align(s.Center),
	)
	row.OnHover(func(in bool) {
		hoveredSig.Set(in)
		stopHover()
		if !in {
			showActSig.Set(false)
			return
		}
		if isActive && hasAction {
			cancelHover = c.After(todoActionHoverDelay, func() {
				cancelHover = nil
				if hoveredSig.Peek() {
					showActSig.Set(true)
				}
			})
		}
	})
	row.Children(func() {
		buildTodoLeadingMark(a, h, sid, sessionID, idx, it, st, act, hasAction, showActSig, unfinished, reduced, p, m)
		txtCol := p.Ink.Alpha(0.88)
		weight := theme.WeightRegular
		if it.Status == workflow.TodoCompleted {
			txtCol = p.InkFaint
		} else if isActive {
			txtCol = p.Ink
			weight = theme.WeightMedium
		}
		ui.Text(it.Content).Key(fmt.Sprintf("todo-txt-%s-%d", sid, idx)).Style(
			s.FontSize(theme.FontBody), s.FontWeight(weight), s.TextColor(txtCol),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
	})
}

func buildTodoCardHead(
	a *state.App,
	h *Host,
	sid, sessionID, headline, countLabel string,
	toggleLabelFn func() string,
	openSig *ui.Signal[bool],
	hasAction bool,
	unfinished int,
	act todoActionSpec,
	st todoStepState,
	reduced bool,
	p theme.Palette,
) {
	headHovered := ui.NewSignal(false)
	head := ui.Box().Key("todo-hd-row-"+sid).Style(s.Width(s.Fill), s.Height(todoCardHeadHeight))
	head.OnHover(headHovered.Set)
	head.Children(func() {
		// 整行铺满的收放按钮层；前景控件位于 ZIndex(1) 并用 PassThrough + IgnoreInput 让点击穿透，仅右侧动作钮接住点击。
		toggle := ui.ButtonBase().Key("todo-hd-"+sid).Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(0),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if headHovered.Get() {
					return p.CardHover
				}
				return s.Transparent
			}),
			theme.HoverAttr(p.Animating),
		).Label(toggleLabelFn).Expanded(openSig)
		toggle.OnClick(func() {
			next := !openSig.Peek()
			a.AgentRuntime.Workflow.TodoOpen[sid] = next
			openSig.Set(next)
		})

		ui.Row().Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(1),
			s.Padding(0, 14), s.Gap(8), s.Align(s.Center),
		).PassThrough(true).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).IgnoreInput(true).Children(func() {
				anim.PlumeScrollText("todo-hd-txt-"+sid, headline, theme.FontCaption, theme.WeightMedium, p.InkMuted, headHovered, reduced)
			})
			ui.Text(countLabel).Style(
				s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint),
				s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(0),
			).IgnoreInput(true)
			if hasAction {
				buildTodoHeadActionButton(a, h, "todo-hd-act-"+sid, sessionID, act, st, unfinished, p)
			}
			ui.Box().Style(s.Shrink(0)).IgnoreInput(true).Children(func() {
				anim.RotatingDropdownChevron(openSig, 12.5, p.IconMuted, reduced)
			})
		})
	})
}
