// bus_wire.go 提供会话作用域动作、草稿清理与可见性检查的 state.Bus 一站式装配入口，为 shell/bus_wire.go 减负。
package sessionops

import (
	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/core/agent"
)

// RequestRevertWithFilesFn 定义带文件变更预演的消息撤回入口签名。
type RequestRevertWithFilesFn func(c *ui.Context, sessionID string, msg *state.ChatMessage, isLastUser bool, fallback func(*ui.Context, string, *state.ChatMessage, bool))

// BusDeps 汇聚 WireBus 所需的壳层与 turnhost 回调，避免 sessionops 反向依赖上层包。
type BusDeps struct {
	StartTurn                 StartTurnFn
	TruncateAndRun            TruncateAndRunFn
	OpenSession               func(sessionID string)
	EffectivePermissionFor    func(cwd string) (agent.PermissionMode, bool, []string)
	RequestEditResend         RequestEditResendFn
	RequestRevertWithFilesFor RequestRevertWithFilesFn
	TogglePlanModeFor         func(c *ui.Context, sessionID string)
	SendChoiceCardMessageFor  func(c *ui.Context, sessionID, cardKey, text string)
}

// ForgetSessionScratchAsync 异步回收被删会话的临时目录、身份预设、文件变更存档、权限覆写与 Agent 运行态。
func ForgetSessionScratchAsync(s *state.App, ids ...string) {
	if s == nil {
		return
	}
	deskmedia.ForgetSessionScratchAsync(s, ids...)
	presets := s.AgentRuntime.PromptPresets
	fc := s.AgentRuntime.Workflow.FileChanges
	hasFC := fc != nil && fc.Store != nil
	if len(ids) > 0 && (presets != nil || hasFC) {
		copied := append([]string(nil), ids...)
		s.TurnWG.Add(1)
		go func() {
			defer s.TurnWG.Done()
			for _, id := range copied {
				if presets != nil {
					presets.Forget(id)
				}
				if hasFC {
					fc.Store.Forget(id)
				}
			}
		}()
	}
	for _, id := range ids {
		ClearSessionPermissionOverride(s, id)
	}
	if s.Agent != nil {
		for _, id := range ids {
			s.Agent.ForgetSession(id)
		}
	}
}

// WireBus 将会话作用域动作、可见性检查、计划模式/选择卡跨会话槽位与会话清理一次性绑定到 state.Bus。
func WireBus(s *state.App, deps BusDeps) {
	if s == nil {
		return
	}
	s.Bus.ForgetSessionScratchAsync = func(ids ...string) {
		ForgetSessionScratchAsync(s, ids...)
	}
	s.Bus.IsSessionVisible = func(sid string) bool {
		return deskwin.IsSessionVisible(s, sid)
	}
	s.Bus.IsSessionHighlightedInSidebar = func(sid string) bool {
		return deskwin.IsSessionHighlightedInSidebar(s, sid)
	}
	s.Bus.EffectivePermissionFor = func(cwd string) (agent.PermissionMode, bool, []string) {
		if deps.EffectivePermissionFor == nil {
			return s.Prefs.ResolvedPermissionMode(), false, nil
		}
		return deps.EffectivePermissionFor(cwd)
	}
	s.Bus.ContinueCurrent = func() { ContinueSession(s, s.CurrentID, deps.StartTurn) }
	s.Bus.ContinueSession = func(sid string) { ContinueSession(s, sid, deps.StartTurn) }
	s.Bus.CarryOnSession = func(sid, prompt string) { CarryOnSession(s, sid, prompt, deps.StartTurn) }
	s.Bus.RetryLastTurn = func() { RetryLastTurnFor(s, s.CurrentID, deps.TruncateAndRun) }
	s.Bus.RetryLastTurnFor = func(sid string) { RetryLastTurnFor(s, sid, deps.TruncateAndRun) }
	s.Bus.BeginInlineEdit = func(c *ui.Context, msg *state.ChatMessage) { BeginInlineEditFor(s, c, "", msg) }
	s.Bus.BeginInlineEditFor = func(c *ui.Context, sid string, msg *state.ChatMessage) { BeginInlineEditFor(s, c, sid, msg) }
	s.Bus.CancelInlineEdit = CancelInlineEdit
	s.Bus.SubmitInlineEdit = func(msg *state.ChatMessage) {
		SubmitInlineEditFor(s, "", msg, deps.RequestEditResend, deps.TruncateAndRun)
	}
	s.Bus.SubmitInlineEditFor = func(sid string, msg *state.ChatMessage) {
		SubmitInlineEditFor(s, sid, msg, deps.RequestEditResend, deps.TruncateAndRun)
	}
	confirmFn := func(c *ui.Context) { ConfirmRevertMessage(s, c) }
	simpleRevertFor := func(c *ui.Context, sid string, msg *state.ChatMessage, isLastUser bool) {
		RequestRevertMessageSimpleFor(s, c, sid, msg, isLastUser, confirmFn)
	}
	s.Bus.ConfirmRevertMessage = confirmFn
	s.Bus.RequestRevertMessage = func(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
		if deps.RequestRevertWithFilesFor != nil {
			deps.RequestRevertWithFilesFor(c, "", msg, isLastUser, simpleRevertFor)
		}
	}
	s.Bus.RequestRevertMessageFor = func(c *ui.Context, sid string, msg *state.ChatMessage, isLastUser bool) {
		if deps.RequestRevertWithFilesFor != nil {
			deps.RequestRevertWithFilesFor(c, sid, msg, isLastUser, simpleRevertFor)
		}
	}
	s.Bus.ForkAtMessage = func(msg *state.ChatMessage) { ForkAtMessageFor(s, "", msg, deps.OpenSession) }
	s.Bus.ForkAtMessageFor = func(sid string, msg *state.ChatMessage) { ForkAtMessageFor(s, sid, msg, deps.OpenSession) }
	s.Bus.TogglePlanMode = func(c *ui.Context) {
		if deps.TogglePlanModeFor != nil {
			deps.TogglePlanModeFor(c, s.CurrentID)
		}
	}
	s.Bus.TogglePlanModeFor = func(c *ui.Context, sid string) {
		if deps.TogglePlanModeFor != nil {
			deps.TogglePlanModeFor(c, sid)
		}
	}
	s.Bus.SendChoiceCardMessage = func(c *ui.Context, cardKey, text string) {
		if deps.SendChoiceCardMessageFor != nil {
			deps.SendChoiceCardMessageFor(c, s.CurrentID, cardKey, text)
		}
	}
	s.Bus.SendChoiceCardMessageFor = func(c *ui.Context, sid, cardKey, text string) {
		if deps.SendChoiceCardMessageFor != nil {
			deps.SendChoiceCardMessageFor(c, sid, cardKey, text)
		}
	}
}
