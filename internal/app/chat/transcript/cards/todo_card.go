// todo_card.go 实现 772px 响应式待办清单浮卡（默认展开、全完成自动隐藏、5 态行记号与悬停 1000ms 暂停/继续/重试）。
package cards

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// TodoFloatMinColumnWidth 对话列宽达到 772px 时待办卡片右上角悬浮，窄于此宽度回落至输入框上方。
	TodoFloatMinColumnWidth float32 = 772
	todoActionHoverDelay            = 1000 * time.Millisecond
)

type todoRowHoverState struct {
	ItemID string
	Since  time.Time
}

// ExtractSessionTodos 从当前会话消息流逆序提取最新一次成功 todo_write 写入的任务清单。
func ExtractSessionTodos(view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc == nil || tc.Name != "todo_write" || tc.IsError || !tc.Done {
				continue
			}
			if items := decodeTodoToolCall(tc); items != nil {
				return items
			}
		}
	}
	return nil
}

// ExtractSessionTodosCached 带消息签名缓存提取待办清单，避免 60fps 渲染热路径每帧重复 json.Unmarshal。
func ExtractSessionTodosCached(a *state.App, view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	var latest *state.ToolCallEntry
	latestMsgIdx := -1
	latestCallIdx := -1
	for i := len(view.Messages) - 1; i >= 0 && latest == nil; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && tc.Name == "todo_write" && !tc.IsError && tc.Done {
				latest = tc
				latestMsgIdx = i
				latestCallIdx = j
				break
			}
		}
	}
	var sig string
	if latest == nil {
		sig = fmt.Sprintf("n:%d", len(view.Messages))
	} else {
		sig = fmt.Sprintf("m:%d:%d:%d:%s:%d:%d",
			len(view.Messages), latestMsgIdx, latestCallIdx, latest.Id, len(latest.Details), len(latest.Input))
	}
	sid := view.UiKey()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		if cached, ok := a.AgentRuntime.Workflow.TodoCache[sid]; ok && cached.Signature == sig {
			return cached.Items
		}
	}
	var items []workflow.TodoItem
	if latest != nil {
		items = decodeTodoToolCall(latest)
	}
	if a != nil {
		a.AgentRuntime.Workflow.TodoCache[sid] = statewf.TodoCacheEntry{
			Signature: sig,
			Items:     items,
		}
	}
	return items
}

func decodeTodoToolCall(tc *state.ToolCallEntry) []workflow.TodoItem {
	if len(tc.Details) > 0 {
		var det workflow.TodoDetails
		if json.Unmarshal(tc.Details, &det) == nil && det.Todos != nil {
			return det.Todos
		}
	}
	if len(tc.Input) > 0 {
		var in struct {
			Todos []workflow.TodoItem `json:"todos"`
		}
		if json.Unmarshal(tc.Input, &in) == nil && in.Todos != nil {
			return in.Todos
		}
	}
	return nil
}

// BuildFloatingTodoCard 在对话列宽 >= 772px 且环境卡片未并排停靠时渲染右上角待办浮卡：
// 窄屏悬浮环境卡展开且下方剩余高度充足时齐边排于正下方；若环境卡占高导致下方剩余不足则自动左移并列避让，并动态夹紧清单高度防底边裁切。
func BuildFloatingTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, colWidth, colHeight float32, p theme.Palette) {
	if a.Overlays.EnvCard.DockedActive || colWidth <= 0 || colWidth < TodoFloatMinColumnWidth {
		return
	}
	todos := ExtractSessionTodosCached(a, view)
	if !workflow.HasOpenTodos(todos) {
		return
	}
	cardW := float32(320)
	rightInset := float32(16)
	topOffset := float32(52)
	listMaxH := float32(240)
	if a.Overlays.EnvCard.OverlayVisible {
		envH := a.Overlays.EnvCard.LastCardHeight
		if envH <= 0 {
			envH = 210
		}
		belowTop := 12 + envH + 8
		availBelow := colHeight - belowTop - 12
		if colHeight > 0 && availBelow < 136 {
			// 环境卡较高时左移至环境卡左侧并列展示，避免被底边输入框区域裁切。
			cardW = 260
			rightInset = 12 + 280 + 10
			topOffset = 12
			listMaxH = min(float32(240), max(float32(88), colHeight-72))
		} else {
			cardW = 280
			rightInset = 12
			topOffset = belowTop
			if colHeight > 0 {
				listMaxH = min(float32(240), max(float32(88), availBelow-44))
			}
		}
	} else if colHeight > 0 {
		listMaxH = min(float32(240), max(float32(88), colHeight-topOffset-56))
	}
	ui.Box(c.Key("todo-float-anchor")).Absolute().Top(topOffset).Right(rightInset).Width(cardW).ZIndex(24).Children(func() {
		buildTodoCardBody(a, h.orEmpty(), c, view, todos, true, listMaxH, p)
	})
}

// BuildDockedTodoCard 在宽屏并排环境卡片下方同栏流式渲染待办卡片，避免悬浮遮挡左栏消息流。
func BuildDockedTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, stageHeight float32, p theme.Palette) {
	todos := ExtractSessionTodosCached(a, view)
	if !workflow.HasOpenTodos(todos) {
		return
	}
	listMaxH := float32(200)
	if stageHeight > 0 {
		listMaxH = min(float32(220), max(float32(88), stageHeight*0.35-44))
	}
	ui.Box(c.Key("todo-dock-slot")).FillWidth().Shrink(0).Children(func() {
		buildTodoCardBody(a, h.orEmpty(), c, view, todos, true, listMaxH, p)
	})
}

// BuildInlineTodoCard 在对话列宽 < 772px 时于输入框上方紧凑渲染待办卡片。
func BuildInlineTodoCard(a *state.App, h *Host, c *ui.Context, view *state.SessionView, colWidth float32, p theme.Palette) {
	if colWidth <= 0 || colWidth >= TodoFloatMinColumnWidth {
		return
	}
	todos := ExtractSessionTodosCached(a, view)
	if !workflow.HasOpenTodos(todos) {
		return
	}
	buildTodoCardBody(a, h.orEmpty(), c, view, todos, false, 200, p)
}

func buildTodoCardBody(a *state.App, h *Host, c *ui.Context, view *state.SessionView, todos []workflow.TodoItem, floating bool, listMaxH float32, p theme.Palette) {
	a.AgentRuntime.Workflow.EnsureInit()
	sid := view.UiKey()
	open, exists := a.AgentRuntime.Workflow.TodoOpen[sid]
	if !exists {
		open = true // 默认展开
	}
	doneCount := 0
	activeStep := ""
	for _, it := range todos {
		if it.Status == workflow.TodoCompleted {
			doneCount++
		} else if activeStep == "" && it.Status == workflow.TodoInProgress {
			activeStep = truncateOneLine(it.Content, 36)
		}
	}

	m := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)
	running := view.Cancel != nil
	failed := view.LastStop != nil && (view.LastStop.Reason == session.StopReasonError || view.LastStop.Reason == session.StopReasonStalled)
	stopped := !running && view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone
	canQuickAction := running || failed || !HasBlockingBackgroundWork(a, view.Id)

	card := ui.Column(c.Key("todo-card-"+sid)).FillWidth().Radius(p.RCard).
		Background(p.Float).Border(1, p.Line).Clip()
	if floating {
		p.ApplyPopoverShadow(card)
	}
	hoverSt := ui.Local(card, "todo-hover", func() todoRowHoverState { return todoRowHoverState{} })
	now := c.Now()

	card.Children(func() {
		ui.Row(c.Key("todo-hd-row-"+sid)).FillWidth().Height(32).Padding(0, 6, 0, 4).
			Gap(4).AlignItems(ui.Center).Children(func() {
			hdrTitle := m.TodoCardTitle(doneCount, len(todos))
			hdr := ui.ButtonBase(c.Key("todo-hd-"+sid)).Grow(1).MinWidth(0).Height(26).Padding(0, 6).Radius(p.RSM).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(hdrTitle).Expanded(open)
			hdrBg := ui.Transparent
			if hdr.Hovered() {
				hdrBg = p.CardHover
			}
			arrowCol := anim.ChevronHoverColor(p, hdr, "todo-chev-col", hdr.Hovered(), p.InkFaint, p.InkMuted)
			p.Hover(hdr.Background(hdrBg)).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Check).Size(12.5, 12.5).TextColor(p.Accent).Shrink(0)
					ui.Text(c, hdrTitle).FontSize(12).FontWeight(500).
						TextColor(p.Ink).FontFeatures("tnum").SingleLine().Shrink(0)
					if running && activeStep != "" {
						ui.Text(c, "· "+activeStep).FontSize(11.5).TextColor(p.InkMuted).
							SingleLine().Grow(1).MinWidth(0).Tooltip(activeStep)
					} else {
						ui.Spacer(c).MinWidth(2)
					}
					anim.RotatingChevron(c, open, 12, arrowCol, 0, reduced)
				})
			})
			hdr.OnClick(func() { a.AgentRuntime.Workflow.TodoOpen[sid] = !open })
			if canQuickAction {
				buildTodoQuickActionButton(a, h, c, "todo-hd-act-"+sid, view.Id, running, failed, p, m)
			}
		})

		var hoveredActive string
		anim.PlumeCollapse(c, "todo-body-"+sid, open, reduced, func() {
			ui.Box(c).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Scroll(c.Key("todo-list-scroll-" + sid)).FillWidth().MaxHeight(listMaxH).
					ScrollbarStyle(layout.SubtleScrollbarStyle(p, 6)).Children(func() {
					ui.Column(c).FillWidth().Padding(2, 6, 6, 6).Gap(2).Children(func() {
						for idx, item := range todos {
							it := item
							isActive := it.Status == workflow.TodoInProgress
							row := ui.Row(c.Key(fmt.Sprintf("todo-row-%s-%d", sid, idx))).FillWidth().
								Padding(4, 6).Gap(7).Radius(p.RSM).AlignItems(ui.Start)
							rowHovered := row.Hovered()
							rowBg := ui.Transparent
							if rowHovered && isActive {
								hoveredActive = it.ID
								rowBg = p.CardHover
							}
							p.Hover(row.Background(rowBg))
							showAction := false
							if rowHovered && isActive && hoverSt.ItemID == it.ID {
								elapsed := now.Sub(hoverSt.Since)
								if elapsed >= todoActionHoverDelay {
									showAction = true
								} else {
									c.After(todoActionHoverDelay - elapsed)
								}
							}
							row.Children(func() {
								buildTodoLeadingMark(a, h, c, sid, idx, it, running, stopped, failed, showAction, reduced, p, m)
								txtCol := p.Ink
								if it.Status == workflow.TodoCompleted {
									txtCol = p.InkFaint
								} else if it.Status == workflow.TodoPending {
									txtCol = p.InkMuted
								}
								tEl := ui.Text(c, it.Content).FontSize(12.5).LineHeight(1.35).TextColor(txtCol).Grow(1).MinWidth(0)
								if it.Status == workflow.TodoCompleted {
									tEl.Strikethrough()
								}
							})
						}
					})
				})
			})
		})
		if hoveredActive != "" {
			if hoverSt.ItemID != hoveredActive {
				hoverSt.ItemID = hoveredActive
				hoverSt.Since = now
				c.After(todoActionHoverDelay)
			}
		} else {
			hoverSt.ItemID = ""
			hoverSt.Since = time.Time{}
		}
	})
}

func buildTodoQuickActionButton(a *state.App, h *Host, c *ui.Context, key, sid string, running, failed bool, p theme.Palette, m locales.Messages) {
	ic := icons.Play
	tip := m.ChatContinue()
	if running {
		ic = icons.Stop
		tip = m.CommonStop()
	} else if failed {
		ic = icons.RotateCcw
		tip = m.RetryConfirmButton()
	}
	btn := ui.ButtonBase(c.Key(key)).Size(20, 20).Radius(p.RSM).Shrink(0).
		Center().Cursor(ui.CursorPointer).Background(p.AccentDim).Label(tip).Tooltip(tip)
	btn.Children(func() { ui.Icon(c, ic).Size(10, 10).TextColor(p.Accent) })
	popoutPane := activePopoutPane(c)
	btn.OnClick(func() {
		if running {
			if sid != "" && h.StopSession != nil {
				h.StopSession(sid)
			} else if h.StopCurrent != nil {
				h.StopCurrent()
			}
		} else if failed && h.RetryTurnFromTodo != nil {
			markConfirmTargetForPane(a, popoutPane, sid)
			h.RetryTurnFromTodo(c)
		} else if sid != "" && h.ContinueSession != nil {
			h.ContinueSession(sid)
		} else if h.ContinueCurrent != nil {
			h.ContinueCurrent()
		}
	})
}

func buildTodoLeadingMark(a *state.App, h *Host, c *ui.Context, sid string, idx int, it workflow.TodoItem, running, stopped, failed, showAction, reduced bool, p theme.Palette, m locales.Messages) {
	if showAction && it.Status == workflow.TodoInProgress {
		buildTodoQuickActionButton(a, h, c, fmt.Sprintf("todo-act-%s-%d", sid, idx), sid, running, failed, p, m)
		return
	}

	// 5 态行记号：已完成绿勾 / 进行中运行旋环 / 进行中失败警示点 / 进行中暂停琥珀点 / 待办灰空圈。
	ui.Box(c).Size(16, 18).Center().Shrink(0).Children(func() {
		switch {
		case it.Status == workflow.TodoCompleted:
			ui.Icon(c, icons.Check).Size(12, 12).TextColor(p.Ok)
		case it.Status == workflow.TodoInProgress && running:
			anim.DrawStatusSpinner(c, 12, p.Accent, reduced)
		case it.Status == workflow.TodoInProgress && failed:
			ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Danger)
		case it.Status == workflow.TodoInProgress && stopped:
			ui.Box(c).Size(8, 8).Radius(4).Background(p.Warning)
		case it.Status == workflow.TodoInProgress:
			ui.Box(c).Size(8, 8).Radius(4).Background(p.Accent)
		default:
			ui.Box(c).Size(10, 10).Radius(5).Border(1.2, p.Line)
		}
	})
}
