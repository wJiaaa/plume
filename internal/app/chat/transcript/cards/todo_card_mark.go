// todo_card_mark.go 负责待办清单卡片的步骤状态判定、标题文案格式化、合成续跑提示词、头部透明图标钮及 13×13 六态行记号。
package cards

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	todoMarkBoxSize  float32 = 15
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

func triggerTodoAction(a *state.App, h *Host, sessionID string, st todoStepState, unfinished int) {
	host := h.orEmpty()
	popoutPane := a.WindowPopoutPane()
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
		host.RetryTurnFromTodo()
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
func buildTodoHeadActionButton(a *state.App, h *Host, key, sessionID string, st todoStepState, unfinished int, pal ui.Reader[theme.Palette], readMsgs func() locales.Messages) {
	actIcon := resolveTodoAction(st, ui.Untrack(readMsgs)).Icon
	tipFn := func() string { return resolveTodoAction(st, readMsgs()).Tip }
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(todoHeadActSize), s.Height(todoHeadActSize), s.Shrink(0),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(s.Transparent), s.TextColor(cur.InkFaint),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
				s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
			)
		}),
	).Label(tipFn).Tooltip(tipFn)
	btn.Children(func() {
		ui.Icon(actIcon).Style(s.Width(todoHeadIconSize), s.Height(todoHeadIconSize), theme.HoverOf(pal))
	})
	btn.OnClick(func() { triggerTodoAction(a, h, sessionID, st, unfinished) })
}

// buildTodoLeadingMark 在固定 15×15 格子里渲染 6 态行记号；
// 对进行中且可操作的条目始终挂载 15×15 透明按钮，悬停 1000ms 后原地切换为动作图标，零排版跳动。
func buildTodoLeadingMark(a *state.App, h *Host, sid, sessionID string, idx int, it workflow.TodoItem, st todoStepState, hasAction bool, showAction *ui.Signal[bool], unfinished int, readRed func() bool, pal ui.Reader[theme.Palette], readMsgs func() locales.Messages) {
	if it.Status == workflow.TodoInProgress && hasAction {
		actIcon := resolveTodoAction(st, ui.Untrack(readMsgs)).Icon
		tipFn := func() string { return resolveTodoAction(st, readMsgs()).Tip }
		btn := ui.ButtonBase().Key(fmt.Sprintf("todo-act-%s-%d", sid, idx)).Style(
			s.Width(todoMarkBoxSize), s.Height(todoMarkBoxSize),
			s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
			theme.HoverOf(pal),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.TextColor(cur.InkFaint), s.Hover(s.TextColor(cur.Ink)), s.Pressed(s.TextColor(cur.Ink)))
			}),
		).Label(tipFn).Tooltip(tipFn)
		btn.Children(func() {
			ui.Show(showAction, func() {
				ui.Icon(actIcon).Style(s.Width(todoRowIconSize), s.Height(todoRowIconSize), theme.HoverOf(pal))
			}, func() {
				renderTodoMarkGlyph(a, it, st, readRed, pal, readMsgs)
			})
		})
		btn.OnClick(func() { triggerTodoAction(a, h, sessionID, st, unfinished) })
		return
	}

	ui.Box().Style(s.Width(todoMarkBoxSize), s.Height(todoMarkBoxSize), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
		renderTodoMarkGlyph(a, it, st, readRed, pal, readMsgs)
	})
}

func renderTodoMarkGlyph(a *state.App, it workflow.TodoItem, st todoStepState, readRed func() bool, pal ui.Reader[theme.Palette], readMsgs func() locales.Messages) {
	switch {
	case it.Status == workflow.TodoCompleted:
		ui.Icon(icons.CheckCircle).Style(s.Width(15), s.Height(15), s.TextColor(palIconMuted(pal)), s.Shrink(0))
	case it.Status == workflow.TodoInProgress && st.Failed:
		ui.Box().Style(s.Width(todoDotSize), s.Height(todoDotSize), s.Radius(todoDotSize/2), s.Background(palDanger(pal))).Label(func() string { return readMsgs().TodoFailed() })
	case it.Status == workflow.TodoInProgress && st.Paused:
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Justify(s.Center)).Label(func() string { return readMsgs().TodoPaused() }).Children(func() {
			ui.Box().Style(s.Width(2), s.Height(8), s.Radius(1), s.Background(palIcon(pal)))
			ui.Box().Style(s.Width(2), s.Height(8), s.Radius(1), s.Background(palIcon(pal)))
		})
	case it.Status == workflow.TodoInProgress && st.Idle:
		drawTodoPulseMatrix(a, pal, nil)
	case it.Status == workflow.TodoInProgress:
		drawTodoPulseMatrix(a, pal, readRed)
	default:
		drawTodoPendingGlyph(pal)
	}
}

func drawTodoPendingGlyph(pal ui.Reader[theme.Palette]) {
	box := ui.Box().Style(s.Width(15), s.Height(15), s.Shrink(0))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy, dia := r.X+r.W/2, r.Y+r.H/2, float32(13.5)
		painter.Border(ui.Rect{X: cx - dia/2, Y: cy - dia/2, W: dia, H: dia}, pal.Peek().IconMuted, 1.25, dia/2)
	})
	theme.RepaintOn(box, pal)
}

// drawTodoPulseMatrix 绘制对齐任务列表参考图的 3×2 横向六点呼吸脉冲点阵动画（每颗清晰可见且与竖排拖拽手柄明确区分）。
func drawTodoPulseMatrix(a *state.App, pal ui.Reader[theme.Palette], readRed func() bool) {
	box := ui.Box().Style(s.Width(15), s.Height(15), s.Shrink(0))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		static := readRed == nil || ui.Untrack(readRed)
		col := pal.Peek().Ink
		var phase float64
		if !static {
			painter.AnimationFrameRate(anim.DecorativeFrameRate)
			const periodMs = 1200.0
			phase = float64(painter.Now().UnixMilli()%int64(periodMs)) / periodMs * 2 * math.Pi
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const dx, dy = float32(4.2), float32(4.2)
		// 顺时针 3×2 六点拓扑：上排左中右 → 下排右中左，波浪流转且最低亮度保持清晰不隐形。
		pts := [6][2]float32{
			{-dx, -dy / 2}, {0, -dy / 2}, {dx, -dy / 2},
			{dx, dy / 2}, {0, dy / 2}, {-dx, dy / 2},
		}
		for i, pt := range pts {
			alpha, rad := float32(0.88), float32(1.4)
			if !static {
				wave := 0.5 + 0.5*math.Sin(phase-float64(i)*math.Pi/3)
				alpha, rad = float32(0.42+0.58*wave), float32(1.25+0.30*wave)
			}
			painter.Fill(ui.Rect{X: cx + pt[0] - rad, Y: cy + pt[1] - rad, W: rad * 2, H: rad * 2}, col.Alpha(alpha), rad)
		}
	})
	theme.RepaintOn(box, pal)
	if readRed != nil && a != nil {
		ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) { box.Repaint() })
	}
}
