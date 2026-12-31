// windows_session_submit.go 负责独立会话窗口的斜杠命令执行、异步命令展开与带附件/引文的消息提交。
package windows

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func (a *view) executeSessionWindowCommand(sw *state.SessionPopoutWindow, action commands.BuiltinAction, rest string, setText func(string)) {
	if problem := sw.EnsurePane().EnsureComposer().LocalCommandError(action, rest); problem != nil {
		a.app.EnqueueSessionWindowToast(sw, *problem)
		return
	}
	if action == commands.ActionManage {
		a.clearSessionWindowText(sw, setText)
		a.host.OpenCommandsSettings()
	} else {
		a.clearSessionWindowInput(sw, setText)
		a.host.ApplySessionProjectForClear(sw.SessionID)
		a.app.ResetDraftModelSelection()
		if a.host.SessionActions != nil {
			a.host.SessionActions.DiscardDraft()
		}
		a.app.SyncKeepAwake()
		if a.app.CurrentID == "" {
			if a.host.SessionActions != nil {
				a.host.SessionActions.ShowSession("")
			}
			a.host.OnWorkspaceChanged()
		} else if a.host.SessionActions != nil {
			a.host.SessionActions.OpenSession("")
		}
	}
	a.notifyAndFocusMainWindow()
}

func (a *view) executeSessionWindowCompact(sw *state.SessionPopoutWindow, note string, setText func(string)) {
	if sw == nil || sw.SessionID == "" || a.host.ExecuteCompactForSession == nil {
		return
	}
	a.host.ExecuteCompactForSession(sw.SessionID, note, func() {
		a.clearSessionWindowInput(sw, setText)
	}, func(t ui.Toast) {
		a.app.EnqueueSessionWindowToast(sw, t)
	})
}

func (a *view) submitPopoutComposer(sessionID, raw string, later bool, setText func(string)) {
	sessWins := a.sessionWindows()
	if sessionID == "" || sessWins == nil {
		return
	}
	if sw := sessWins[sessionID]; sw != nil {
		a.submitSessionWindowComposer(sw, raw, later, setText)
	}
}

// tryDispatchSessionWindowCommand 处理独立会话窗中以 / 或 $ 开头的内置及插件命令，消费后返回 true。
func (a *view) tryDispatchSessionWindowCommand(sw *state.SessionPopoutWindow, trimmed string, later bool, setText func(string)) bool {
	inv, ok := commands.ParseInvocation(trimmed)
	if !ok {
		return false
	}
	if inv.Trigger == '$' {
		if a.host.ExecutePluginDollarCommand != nil && a.host.ExecutePluginDollarCommand(sw.SessionID, inv.Name, inv.Rest) {
			a.clearSessionWindowInput(sw, setText)
			return true
		}
		return false
	}
	if inv.Trigger != '/' {
		return false
	}
	switch inv.Name {
	case "clear":
		a.executeSessionWindowCommand(sw, commands.ActionClear, inv.Rest, setText)
		return true
	case "commands":
		a.executeSessionWindowCommand(sw, commands.ActionManage, inv.Rest, setText)
		return true
	case "compact":
		a.executeSessionWindowCompact(sw, inv.Rest, setText)
		return true
	case "plan":
		a.host.ExecuteSlashPlanFor(sw.SessionID, inv.Rest, func() {
			a.clearSessionWindowInput(sw, setText)
		}, func(task string) {
			a.submitSessionWindowComposer(sw, task, later, setText)
		})
		return true
	default:
		if a.host.ExecutePluginSlashCommand == nil {
			return false
		}
		switch a.host.ExecutePluginSlashCommand(sw.SessionID, inv.Name, inv.Rest) {
		case stateplugins.CommandExecDispatched:
			a.clearSessionWindowInput(sw, setText)
			return true
		case stateplugins.CommandExecBlocked:
			return true
		}
		return false
	}
}

// submitSessionWindowComposer 处理独立会话窗发送：内置 /clear、/commands、/compact、/plan 与 @compact 免模型校验，支持附件/引文、自定义命令异步展开与 steer/排队。
func (a *view) submitSessionWindowComposer(sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	if sw == nil || sw.Closing || sw.SessionID == "" {
		return
	}
	cp := sw.EnsurePane()
	draft := cp.EnsureComposer()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0 {
		return
	}
	if a.tryDispatchSessionWindowCommand(sw, trimmed, later, setText) {
		return
	}
	if note, ok := commands.ParseAtCompactCommand(trimmed); ok {
		a.executeSessionWindowCompact(sw, note, setText)
		return
	}
	if sw.Expanding || draft.HasLoadingAttachments() {
		return
	}
	view := a.app.Views[sw.SessionID]
	if view == nil || view.Disposed || view.Loading || view.Truncating {
		return
	}
	if view.Compacting {
		a.app.EnqueueSessionWindowToast(sw, ui.Toast{Title: locales.CompactInProgressSendError(), Type: "error"})
		return
	}
	if _, ok := a.host.ModelForSession(sw.SessionID); !ok || (a.app.RT == nil || a.app.RT.Agent == nil) {
		return
	}

	atts := append([]pane.PendingAttachment(nil), draft.Attachments...)
	qs := append([]pane.DraftQuote(nil), draft.Quotes...)
	// 仅在独立会话窗人类直发纯文本（非排队、非斜杠/$/@命令、无附件/引文）且本窗绑定会话有未结算 ask_user 时直回结算。
	if !later && trimmed != "" && len(atts) == 0 && len(qs) == 0 &&
		!strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "$") && !strings.HasPrefix(trimmed, "@") &&
		a.host.TryAnswerPendingQuestionFromChat != nil &&
		a.host.TryAnswerPendingQuestionFromChat(sw.SessionID, trimmed) {
		a.clearSessionWindowInput(sw, setText)
		if sw.Win != nil {
			sw.Win.Update(func() {})
		}
		return
	}
	if trimmed == "" {
		if a.host.SendMessageToViewWithDelivery(view, false, "", atts, qs, commands.DeliveryDefault, later) {
			a.clearSessionWindowInput(sw, setText)
		}
		if sw.Win != nil {
			sw.Win.Update(func() {})
		}
		return
	}

	initialInput := draft.Input
	initialSyncSeq := draft.ComposerSignals().DraftSyncSeq()
	sw.Expanding = true
	syncText, syncDeliver, syncErr, async := a.host.ExpandComposerForSessionAsync(sw.SessionID, raw, func(text string, deliver commands.Delivery, errMsg string) {
		sw.Expanding = false
		if sw.Closing {
			return
		}
		if errMsg != "" {
			a.app.EnqueueSessionWindowToast(sw, ui.Toast{Title: errMsg, Type: "error"})
			return
		}
		syncChanged := draft.ComposerSignals().DraftSyncSeq() != initialSyncSeq
		if draft.Input != initialInput || syncChanged || !slices.Equal(draft.Attachments, atts) || !state.DraftQuotesEqual(draft.Quotes, qs) {
			return
		}
		v := a.app.Views[sw.SessionID]
		if v != view || v.Disposed || v.Loading || v.Truncating {
			return
		}
		if v.Compacting {
			a.app.EnqueueSessionWindowToast(sw, ui.Toast{Title: locales.CompactInProgressSendError(), Type: "error"})
			return
		}
		if _, ok := a.host.ModelForSession(sw.SessionID); !ok {
			return
		}
		if a.host.SendMessageToViewWithDelivery(v, false, text, atts, qs, deliver, later) {
			if a.host.OnHumanComposerAccepted != nil {
				a.host.OnHumanComposerAccepted(sw.SessionID, raw)
			}
			a.clearSessionWindowInput(sw, nil)
		}
		if sw.Win != nil {
			sw.Win.Update(func() {})
		}
	})
	if async {
		return
	}
	sw.Expanding = false
	if syncErr != "" {
		a.app.EnqueueSessionWindowToast(sw, ui.Toast{Title: syncErr, Type: "error"})
		return
	}
	if a.host.SendMessageToViewWithDelivery(view, false, syncText, atts, qs, syncDeliver, later) {
		if a.host.OnHumanComposerAccepted != nil {
			a.host.OnHumanComposerAccepted(sw.SessionID, raw)
		}
		a.clearSessionWindowInput(sw, setText)
	}
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}
