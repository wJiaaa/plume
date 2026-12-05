// todo_card.go 实现 772px 响应式待办清单浮卡（对齐 Electron todo 插件：材质/定位、弹出与位置动画、36px 动态标题栏与单行渐隐跑马灯）。
package cards

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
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

type todoRowHoverState struct {
	ItemKey string
	Since   time.Time
}

// HasOpenSessionTodos 报告指定会话是否存在尚未全部完成的待办清单。
func HasOpenSessionTodos(a *state.App, view *state.SessionView) bool {
	return workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// BuildFloatingTodoCard 在对话列宽 >= 772px 且环境卡片未并排停靠时渲染右上角待办浮卡（对齐 Electron top-3 right-4 w-[320px]）：
// 同会话从无待办首次出现时以右上角为锚点 150ms 柔和弹出；悬浮环境卡开合时 Top/Right/Width 150ms 平滑让位与归位。
func BuildFloatingTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, colWidth, colHeight float32, p theme.Palette) {
	if a.Prefs.TodoInTranscript() {
		return
	}
	envState := a.EnvCardStateFor(a.Overlays.RenderPane)
	if (envState != nil && envState.DockedActive) || colWidth <= 0 || colWidth < TodoFloatMinColumnWidth {
		return
	}
	sid := ""
	if view != nil {
		sid = view.UiKey()
	}
	todos := ExtractSessionTodosCached(a, view)
	hasOpen := workflow.HasOpenTodos(todos)
	reduced := a.ReduceMotion(c)

	slot := ui.Box(c.Key("todo-float-slot")).Absolute().Fill().PassThrough().ZIndex(24)
	mst := ui.Local(slot, "todo-float-motion", func() todoCardMotionState { return todoCardMotionState{} })
	if !hasOpen {
		mst.lastSID = sid
		mst.hadOpen = false
		mst.positioned = false
		return
	}
	targetW := todoCardFloatWidth
	targetRight := todoCardFloatRight
	targetTop := todoCardFloatTop
	listMaxH := clampTodoListMaxH(colHeight, colHeight-targetTop-todoCardHeadHeight-16)
	if envState != nil && envState.OverlayVisible {
		envH := envState.LastCardHeight
		if envH <= 0 {
			envH = 210
		}
		belowTop := todoCardFloatTop + envH + todoCardEnvGap
		availBelow := colHeight - belowTop - todoCardFloatTop
		if colHeight > 0 && availBelow < 136 {
			// 环境卡较高时左移至环境卡左侧并列展示，避免被底边输入框区域裁切。
			targetW = 260
			targetRight = todoCardFloatTop + todoCardDockWidth + 10
			targetTop = todoCardFloatTop
			listMaxH = clampTodoListMaxH(colHeight, colHeight-72)
		} else {
			targetW = todoCardDockWidth
			targetRight = todoCardFloatTop
			targetTop = belowTop
			if colHeight > 0 {
				listMaxH = clampTodoListMaxH(colHeight, availBelow-todoCardHeadHeight-8)
			}
		}
	}
	enterEffect := syncTodoEnterEffect(c, mst, sid, reduced, 1, 0)
	instantPos := reduced || !mst.positioned || mst.lastSID != sid
	posAnim := ui.Animation{Duration: theme.CardEnterDuration, Ease: anim.EasePlumeOut}
	mst.lastSID = sid
	mst.hadOpen = true
	mst.positioned = true

	slot.Children(func() {
		anchor := ui.Box(c.Key("todo-float-anchor")).Absolute().ZIndex(24)
		curTop := anim.AnimateToOrJump(anchor, "todo-pos-top", targetTop, posAnim, instantPos)
		curRight := anim.AnimateToOrJump(anchor, "todo-pos-right", targetRight, posAnim, instantPos)
		curW := anim.AnimateToOrJump(anchor, "todo-pos-w", targetW, posAnim, instantPos)
		anchor.Top(curTop).Right(curRight).Width(curW).Children(func() {
			buildTodoCardBody(a, h.orEmpty(), c, view, todos, true, listMaxH, enterEffect, p)
		})
	})
}

// BuildDockedTodoCard 在宽屏并排环境卡片下方同栏流式渲染待办卡片，避免悬浮遮挡左栏消息流。
func BuildDockedTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, stageHeight float32, p theme.Palette) {
	if a.Prefs.TodoInTranscript() {
		return
	}
	sid := ""
	if view != nil {
		sid = view.UiKey()
	}
	todos := ExtractSessionTodosCached(a, view)
	hasOpen := workflow.HasOpenTodos(todos)
	slot := ui.Box(c.Key("todo-dock-slot")).FillWidth().Shrink(0)
	mst := ui.Local(slot, "todo-dock-motion", func() todoCardMotionState { return todoCardMotionState{} })
	if !hasOpen {
		mst.lastSID = sid
		mst.hadOpen = false
		return
	}
	enterEffect := syncTodoEnterEffect(c, mst, sid, a.ReduceMotion(c), 1, 0)
	mst.lastSID = sid
	mst.hadOpen = true
	listMaxH := clampTodoListMaxH(stageHeight, stageHeight*todoCardListVHFraction-todoCardHeadHeight)
	slot.Children(func() {
		buildTodoCardBody(a, h.orEmpty(), c, view, todos, true, listMaxH, enterEffect, p)
	})
}

// BuildInlineTodoCard 在对话列宽 < 772px 时于输入框上方紧凑渲染待办卡片（card 实底、无浮层阴影、底中锚点弹出）。
func BuildInlineTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, colWidth float32, p theme.Palette) {
	if a.Prefs.TodoInTranscript() || colWidth <= 0 || colWidth >= TodoFloatMinColumnWidth {
		return
	}
	sid := ""
	if view != nil {
		sid = view.UiKey()
	}
	todos := ExtractSessionTodosCached(a, view)
	hasOpen := workflow.HasOpenTodos(todos)
	slot := ui.Box(c.Key("todo-inline-slot")).FillWidth().Shrink(0)
	mst := ui.Local(slot, "todo-inline-motion", func() todoCardMotionState { return todoCardMotionState{} })
	if !hasOpen {
		mst.lastSID = sid
		mst.hadOpen = false
		return
	}
	enterEffect := syncTodoEnterEffect(c, mst, sid, a.ReduceMotion(c), 0.5, 1)
	mst.lastSID = sid
	mst.hadOpen = true
	_, winH := c.Size()
	listMaxH := clampTodoListMaxH(winH, todoCardListMaxHeight)
	slot.Children(func() {
		buildTodoCardBody(a, h.orEmpty(), c, view, todos, false, listMaxH, enterEffect, p)
	})
}

// BuildTranscriptTodoCard 在「会话末尾」模式下将待办清单直接嵌在消息流最下方（跟随正文列宽与滚动，无浮层阴影）。
func BuildTranscriptTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, p theme.Palette) {
	if !a.Prefs.TodoInTranscript() {
		return
	}
	sid := ""
	if view != nil {
		sid = view.UiKey()
	}
	todos := ExtractSessionTodosCached(a, view)
	hasOpen := workflow.HasOpenTodos(todos)
	slot := ui.Box(c.Key("todo-transcript-slot")).FillWidth().Shrink(0)
	mst := ui.Local(slot, "todo-transcript-motion", func() todoCardMotionState { return todoCardMotionState{} })
	if !hasOpen {
		mst.lastSID = sid
		mst.hadOpen = false
		return
	}
	enterEffect := syncTodoEnterEffect(c, mst, sid, a.ReduceMotion(c), 0.5, 1)
	mst.lastSID = sid
	mst.hadOpen = true
	slot.Children(func() {
		buildTodoCardBody(a, h.orEmpty(), c, view, todos, false, todoCardTranscriptMaxH, enterEffect, p)
	})
}

func buildTodoCardBody(a *state.App, h *Host, c *ui.Context, view *state.SessionView, todos []workflow.TodoItem, floating bool, listMaxH float32, enterEffect ui.Effect, p theme.Palette) {
	a.AgentRuntime.Workflow.EnsureInit()
	sid := view.UiKey()
	open, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		open = true // 默认展开
	}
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

	m := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)
	st := resolveTodoStepState(view)
	act := resolveTodoAction(st, m)
	hasAction := activeItem != nil && !st.Blocked && (st.Running || st.Failed || !HasBlockingBackgroundWork(a, view.Id))
	headline := formatTodoHeadline(activeItem, st, m)
	countLabel := fmt.Sprintf("%d/%d", doneCount, len(todos))
	toggleLabel := headline + " " + countLabel
	if !open && pendingCount > 0 {
		toggleLabel += " · " + m.TodoPendingCount(pendingCount)
	}

	surface := p.Card
	borderCol := p.LineSoft
	if floating {
		surface = p.Float
		borderCol = p.LineFloat
	}
	card := ui.Column(c.Key("todo-card-"+sid)).FillWidth().Radius(p.RCard).
		Background(surface).Border(1, borderCol).Clip()
	if floating {
		p.ApplyPopoverShadow(card)
	}
	if enterEffect != nil {
		card.Effect(enterEffect)
	}
	hoverSt := ui.Local(card, "todo-hover", func() todoRowHoverState { return todoRowHoverState{} })
	scrollSt := ui.Local(card, "todo-scroll-st", func() ui.ScrollState { return ui.ScrollState{} })
	now := c.Now()

	card.Children(func() {
		buildTodoCardHead(a, h, c, sid, view.Id, headline, countLabel, toggleLabel, open, hasAction, unfinished, act, st, reduced, p)

		var hoveredActive string
		anim.PlumeCollapse(c, "todo-body-"+sid, open, reduced, func() {
			ui.Box(c).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(borderCol).Children(func() {
				layout.NativeScroll(c, p, "todo-list-scroll-"+sid, scrollSt, layout.NativeScrollOptions{
					MaxHeight:   listMaxH,
					GuardNested: true,
					Reduced:     reduced,
					TopInset:    2,
					BottomInset: 2,
				}, func() {
					ui.Column(c).FillWidth().Padding(6).Children(func() {
						for idx, item := range todos {
							it := item
							isActive := it.Status == workflow.TodoInProgress
							itemKey := it.ID
							if itemKey == "" {
								itemKey = fmt.Sprintf("#%d", idx)
							}
							row := ui.Row(c.Key(fmt.Sprintf("todo-row-%s-%d", sid, idx))).FillWidth().
								Padding(5, 6).Gap(8).Radius(p.RSM).AlignItems(ui.Center)
							rowHovered := row.Hovered()
							showAction := false
							if rowHovered && isActive && hasAction {
								hoveredActive = itemKey
								if hoverSt.ItemKey == itemKey {
									elapsed := now.Sub(hoverSt.Since)
									if elapsed >= todoActionHoverDelay {
										showAction = true
									} else {
										c.After(todoActionHoverDelay - elapsed)
									}
								}
							}
							row.Children(func() {
								buildTodoLeadingMark(a, h, c, sid, view.Id, idx, it, st, act, hasAction, showAction, unfinished, reduced, p, m)
								txtCol := p.Ink
								var strike bool
								var strikeCol ui.Color
								if it.Status == workflow.TodoCompleted {
									txtCol = p.InkFaint
									strike = true
									strikeCol = p.InkFaint.Alpha(0.45)
								} else if it.Status == workflow.TodoPending {
									txtCol = p.InkMuted
								}
								anim.PlumeScrollTextStyled(
									c,
									fmt.Sprintf("todo-txt-%s-%d", sid, idx),
									it.Content,
									theme.FontControl,
									theme.WeightRegular,
									txtCol,
									rowHovered,
									reduced,
									strike,
									strikeCol,
								)
							})
						}
					})
				})
			})
		})
		if hoveredActive != "" {
			if hoverSt.ItemKey != hoveredActive {
				hoverSt.ItemKey = hoveredActive
				hoverSt.Since = now
				c.After(todoActionHoverDelay)
			}
		} else {
			hoverSt.ItemKey = ""
			hoverSt.Since = time.Time{}
		}
	})
}

func buildTodoCardHead(
	a *state.App,
	h *Host,
	c *ui.Context,
	sid, sessionID, headline, countLabel, toggleLabel string,
	open, hasAction bool,
	unfinished int,
	act todoActionSpec,
	st todoStepState,
	reduced bool,
	p theme.Palette,
) {
	head := ui.Box(c.Key("todo-hd-row-" + sid)).FillWidth().Height(todoCardHeadHeight)
	headHovered := head.Hovered()
	head.Children(func() {
		// 整行铺满的收放按钮层；前景控件位于 ZIndex(1) 并用 PassThrough + IgnoreInput 让点击穿透，仅右侧动作钮接住点击。
		toggleBg := ui.Transparent
		if headHovered {
			toggleBg = p.CardHover
		}
		toggle := ui.ButtonBase(c.Key("todo-hd-" + sid)).Absolute().Fill().ZIndex(0).
			Cursor(ui.CursorPointer).Label(toggleLabel).Expanded(open)
		p.Hover(toggle.Background(toggleBg))
		toggle.OnClick(func() { a.AgentRuntime.Workflow.TodoOpen[sid] = !open })

		ui.Row(c).Absolute().Fill().ZIndex(1).Padding(0, 12).Gap(8).AlignItems(ui.Center).PassThrough().Children(func() {
			ui.Icon(c, icons.ListTodo).Size(13, 13).TextColor(p.InkFaint).Shrink(0).IgnoreInput(true)
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).IgnoreInput(true).Children(func() {
				anim.PlumeScrollText(c, "todo-hd-txt-"+sid, headline, theme.FontBody, theme.WeightRegular, p.Ink, headHovered, reduced)
			})
			ui.Text(c, countLabel).FontSize(theme.FontCaption).TextColor(p.InkFaint).
				FontFeatures("tnum").SingleLine().Shrink(0).IgnoreInput(true)
			if hasAction {
				buildTodoHeadActionButton(a, h, c, "todo-hd-act-"+sid, sessionID, act, st, unfinished, p)
			}
			ui.Box(c).Shrink(0).IgnoreInput(true).Children(func() {
				anim.RotatingDropdownChevron(c, open, 12.5, p.InkFaint, reduced)
			})
		})
	})
}
