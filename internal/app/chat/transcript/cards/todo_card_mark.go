// todo_card_mark.go 负责待办清单卡片的步骤状态判定、标题文案格式化、合成续跑提示词、头部透明图标钮及 13×13 六态行记号。
package cards

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	todoMarkBoxSize  float32 = 13
	todoDotSize      float32 = 7
	todoHeadActSize  float32 = 20
	todoHeadIconSize float32 = 11.5
	todoRowIconSize  float32 = 11

	// 发给模型的合成续跑提示词，严格对齐 Electron todo 插件 CARRY_ON_PROMPTS / retryStepDetail。
	todoRetryStepPrompt      = "重试刚才失败的那一步。"
	todoCarryOnPausedPrompt  = "继续，从暂停的地方接着做。"
	todoCarryOnStoppedPrompt = "继续，从中断的地方接着做。"
	todoCarryOnFinishPrompt  = "继续，把清单里没做完的做完。"
)

// todoStepState 刻画进行中待办项所处的真实轮次状态（对齐 Electron stepState）：
// 仅用户主动按停算 Paused；安全策略拦截算 Blocked；其余未运行且未出错态为 Idle。
type todoStepState struct {
	Running    bool
	Paused     bool
	Failed     bool
	Idle       bool
	Blocked    bool
	StopReason session.TurnStopReason
}

type todoActionSpec struct {
	Icon *ui.SVG
	Tip  string
}

func resolveTodoStepState(view *state.SessionView) todoStepState {
	if view == nil {
		return todoStepState{Idle: true}
	}
	running := view.Cancel != nil
	var lastAssistant *state.ChatMessage
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if m := view.Messages[i]; m != nil && !m.Mine {
			lastAssistant = m
			break
		}
	}
	var stopReason session.TurnStopReason
	if view.LastStop != nil {
		stopReason = view.LastStop.Reason
	}
	blocked := lastAssistant != nil && lastAssistant.Failed != "" && lastAssistant.FailedHint == "blocked"
	lastFailed := lastAssistant != nil && lastAssistant.Failed != "" && !lastAssistant.Stopped
	paused := !running && stopReason == session.StopReasonAborted
	failed := !running && !paused && !blocked && (lastFailed || stopReason == session.StopReasonError)
	return todoStepState{
		Running:    running,
		Paused:     paused,
		Failed:     failed,
		Idle:       !running && !paused && !failed,
		Blocked:    blocked,
		StopReason: stopReason,
	}
}

func resolveTodoAction(st todoStepState, m locales.Messages) todoActionSpec {
	switch {
	case st.Running:
		return todoActionSpec{Icon: icons.PauseOutline, Tip: m.TodoPause()}
	case st.Failed:
		return todoActionSpec{Icon: icons.RotateCw, Tip: m.TodoRetryStep()}
	default:
		return todoActionSpec{Icon: icons.PlayOutline, Tip: m.TodoResume()}
	}
}

func formatTodoHeadline(active *workflow.TodoItem, st todoStepState, m locales.Messages) string {
	if active == nil {
		return m.TodoNotStarted()
	}
	if st.Paused {
		return m.TodoPausedAt(active.Content)
	}
	if st.Running {
		if active.ActiveForm != "" {
			return active.ActiveForm
		}
		return active.Content
	}
	return m.TodoStalledAt(active.Content)
}

// resolveTodoCarryOnPrompt 按上一轮停止原因选择发给模型的合成续跑话术（对齐 Electron carryOnPrompt）。
func resolveTodoCarryOnPrompt(st todoStepState, unfinished int) string {
	if st.Failed {
		return todoRetryStepPrompt
	}
	switch st.StopReason {
	case session.StopReasonAborted:
		return todoCarryOnPausedPrompt
	case session.StopReasonError, session.StopReasonInterrupted, session.StopReasonMaxTurns, session.StopReasonStalled:
		return todoCarryOnStoppedPrompt
	default:
		if unfinished > 0 {
			return todoCarryOnFinishPrompt
		}
		return todoCarryOnPausedPrompt
	}
}

func triggerTodoAction(a *state.App, h *Host, c *ui.Context, sessionID string, st todoStepState, unfinished int) {
	host := h.orEmpty()
	popoutPane := activePopoutPane(c)
	if st.Running {
		if sessionID != "" && host.StopSession != nil {
			host.StopSession(sessionID)
		} else if host.StopCurrent != nil {
			host.StopCurrent()
		}
		return
	}
	prompt := resolveTodoCarryOnPrompt(st, unfinished)
	if sessionID != "" && host.CarryOnSession != nil {
		host.CarryOnSession(sessionID, prompt)
		return
	}
	if st.Failed && host.RetryTurnFromTodo != nil {
		markConfirmTargetForPane(a, popoutPane, sessionID)
		host.RetryTurnFromTodo(c)
		return
	}
	if sessionID != "" && host.ContinueSession != nil {
		host.ContinueSession(sessionID)
	} else if host.ContinueCurrent != nil {
		host.ContinueCurrent()
	}
}

// buildTodoHeadActionButton 渲染对齐 Electron IconButton(size="xs") 的安静透明动作钮：
// 平时无底色 + ink-faint，悬停出 card-hover + ink，按下升至 elevated。
func buildTodoHeadActionButton(a *state.App, h *Host, c *ui.Context, key, sessionID string, act todoActionSpec, st todoStepState, unfinished int, p theme.Palette) {
	btn := ui.ButtonBase(c.Key(key)).Size(todoHeadActSize, todoHeadActSize).Radius(p.RSM).Shrink(0).
		Center().Cursor(ui.CursorPointer).Label(act.Tip).Tooltip(act.Tip)
	bg := ui.Transparent
	fg := p.InkFaint
	switch {
	case btn.Pressed():
		bg = p.Elevated
		fg = p.Ink
	case btn.Hovered():
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		p.Hover(ui.Icon(c, act.Icon).Size(todoHeadIconSize, todoHeadIconSize).TextColor(fg))
	})
	btn.OnClick(func() { triggerTodoAction(a, h, c, sessionID, st, unfinished) })
}

// buildTodoLeadingMark 在固定 13×13 格子里渲染 6 态行记号；
// 对进行中且可操作的条目始终挂载 13×13 透明按钮，悬停 1000ms 后原地切换为动作图标，零排版跳动。
func buildTodoLeadingMark(
	a *state.App,
	h *Host,
	c *ui.Context,
	sid, sessionID string,
	idx int,
	it workflow.TodoItem,
	st todoStepState,
	act todoActionSpec,
	hasAction, showAction bool,
	unfinished int,
	reduced bool,
	p theme.Palette,
	m locales.Messages,
) {
	if it.Status == workflow.TodoInProgress && hasAction {
		btn := ui.ButtonBase(c.Key(fmt.Sprintf("todo-act-%s-%d", sid, idx))).
			Size(todoMarkBoxSize, todoMarkBoxSize).Center().Shrink(0).
			Cursor(ui.CursorPointer).Label(act.Tip).Tooltip(act.Tip)
		btn.Children(func() {
			if showAction {
				fg := p.InkFaint
				if btn.Hovered() || btn.Pressed() {
					fg = p.Ink
				}
				p.Hover(ui.Icon(c, act.Icon).Size(todoRowIconSize, todoRowIconSize).TextColor(fg))
				return
			}
			renderTodoMarkGlyph(c, it, st, reduced, p, m)
		})
		btn.OnClick(func() { triggerTodoAction(a, h, c, sessionID, st, unfinished) })
		return
	}

	ui.Box(c).Size(todoMarkBoxSize, todoMarkBoxSize).Center().Shrink(0).Children(func() {
		renderTodoMarkGlyph(c, it, st, reduced, p, m)
	})
}

func renderTodoMarkGlyph(c *ui.Context, it workflow.TodoItem, st todoStepState, reduced bool, p theme.Palette, m locales.Messages) {
	switch {
	case it.Status == workflow.TodoCompleted:
		ui.Icon(c, icons.CheckBold).Size(todoRowIconSize, todoRowIconSize).TextColor(p.Ok)
	case it.Status == workflow.TodoInProgress && st.Failed:
		ui.Box(c).Size(todoDotSize, todoDotSize).Radius(todoDotSize / 2).
			Background(p.Danger).Label(m.TodoFailed())
	case it.Status == workflow.TodoInProgress && st.Paused:
		ui.Row(c).Gap(2).Center().Label(m.TodoPaused()).Children(func() {
			ui.Box(c).Size(2, 8).Radius(1).Background(p.InkFaint)
			ui.Box(c).Size(2, 8).Radius(1).Background(p.InkFaint)
		})
	case it.Status == workflow.TodoInProgress && st.Idle:
		ui.Box(c).Size(todoDotSize, todoDotSize).Radius(todoDotSize / 2).Background(p.Accent)
	case it.Status == workflow.TodoInProgress:
		anim.DrawActionSpinner(c, todoMarkBoxSize, p.Accent, reduced)
	default:
		ui.Icon(c, icons.CircleDashed).Size(todoMarkBoxSize, todoMarkBoxSize).TextColor(p.InkFaint)
	}
}
