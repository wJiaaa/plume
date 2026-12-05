// windows_session_submit.go 负责独立会话窗口的斜杠命令执行、异步命令展开与带附件/引文的消息提交。
package windows

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func (a *view) executeSessionWindowClear(sw *state.SessionPopoutWindow, rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if strings.TrimSpace(rest) != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: m.CmdNoArgs(), Type: "warning"})
		return false
	}
	a.clearSessionWindowInput(sw, setText)
	a.Bus.ApplySessionProjectForClear(sw.SessionID)
	delete(a.Drafts, "")
	if entry := a.SessionUIStore[""]; entry != nil {
		entry.Draft = state.SessionDraft{}
	}
	a.Bus.DisposeSessionView(a.Draft)
	a.Draft = nil
	a.SyncKeepAwake()
	if a.CurrentID == "" {
		a.Bus.ClearComposerDraft(nil)
		a.Bus.ShowSession("")
		a.Bus.OnWorkspaceChanged()
	} else {
		a.Bus.OpenSession("")
	}
	if a.Update != nil {
		a.Update(func() {})
	}
	if a.FocusMainWindow != nil {
		a.FocusMainWindow()
	}
	return true
}

func (a *view) executeSessionWindowManage(sw *state.SessionPopoutWindow, rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if strings.TrimSpace(rest) != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: m.CmdNoArgs(), Type: "error"})
		return false
	}
	a.clearSessionWindowInput(sw, setText)
	a.Bus.OpenCommandsSettings()
	if a.Update != nil {
		a.Update(func() {})
	}
	if a.FocusMainWindow != nil {
		a.FocusMainWindow()
	}
	return true
}

func (a *view) executeSessionWindowCompact(sw *state.SessionPopoutWindow, note string, setText func(string)) {
	if sw == nil || sw.SessionID == "" || a.Bus.ExecuteCompactForSession == nil {
		return
	}
	a.Bus.ExecuteCompactForSession(sw.SessionID, note, func() {
		a.clearSessionWindowInput(sw, setText)
	}, func(t ui.Toast) {
		a.pushSessionWindowToast(sw, t)
	})
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

func (a *view) executeSessionWindowPlan(sw *state.SessionPopoutWindow, rest string, later bool, setText func(string)) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	task := strings.TrimSpace(rest)
	if task == "" {
		if a.Bus.TogglePlanModeFor != nil {
			a.Bus.TogglePlanModeFor(nil, sw.SessionID)
		}
		a.clearSessionWindowInput(sw, setText)
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	if !a.AgentRuntime.Workflow.PlanModeBySess[sw.SessionID] && a.Bus.TogglePlanModeFor != nil {
		a.Bus.TogglePlanModeFor(nil, sw.SessionID)
	}
	a.submitSessionWindowComposer(sw, task, later, setText)
}

func (a *view) submitPopoutComposer(sessionID, raw string, later bool, setText func(string)) {
	if sessionID == "" || a.SessionWindows == nil {
		return
	}
	if sw := a.SessionWindows[sessionID]; sw != nil {
		a.submitSessionWindowComposer(sw, raw, later, setText)
	}
}

// submitSessionWindowComposer 处理独立会话窗发送：内置 /clear、/commands、/compact、/plan 与 @compact 免模型校验，支持附件/引文、自定义命令异步展开与 steer/排队。
func (a *view) submitSessionWindowComposer(sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	cp := sw.EnsurePane()
	draft := &cp.Composer
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0 {
		return
	}
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' {
		switch inv.Name {
		case "clear":
			a.executeSessionWindowClear(sw, inv.Rest, setText)
			return
		case "commands":
			a.executeSessionWindowManage(sw, inv.Rest, setText)
			return
		case "compact":
			a.executeSessionWindowCompact(sw, inv.Rest, setText)
			return
		case "plan":
			a.executeSessionWindowPlan(sw, inv.Rest, later, setText)
			return
		default:
			if a.AgentRuntime.Plugins != nil && a.AgentRuntime.Plugins.ExecuteSlashCommand(sw.SessionID, inv.Name, inv.Rest) {
				a.clearSessionWindowInput(sw, setText)
				return
			}
		}
	}
	if note, ok := commands.ParseAtCompactCommand(trimmed); ok {
		a.executeSessionWindowCompact(sw, note, setText)
		return
	}
	if sw.Expanding {
		return
	}
	view := a.Views[sw.SessionID]
	if view == nil || view.Disposed || view.Loading || view.Truncating {
		return
	}
	if _, ok := a.Bus.ModelForSession(sw.SessionID); !ok || a.Agent == nil {
		return
	}

	atts := append([]state.PendingAttachment(nil), draft.Attachments...)
	qs := append([]state.DraftQuote(nil), draft.Quotes...)
	if trimmed == "" {
		a.clearSessionWindowInput(sw, setText)
		a.Bus.SendMessageToViewWithDelivery(view, false, "", atts, qs, commands.DeliveryDefault, later)
		if sw.Win != nil {
			sw.Win.Update(func() {})
		}
		return
	}

	initialInput := draft.Input
	sw.Expanding = true
	syncText, syncDeliver, syncErr, async := a.Bus.ExpandComposerForSessionAsync(sw.SessionID, raw, func(text string, deliver commands.Delivery, errMsg string) {
		sw.Expanding = false
		if sw.Closing {
			return
		}
		if errMsg != "" {
			a.pushSessionWindowToast(sw, ui.Toast{Title: errMsg, Type: "error"})
			return
		}
		if draft.Input != initialInput {
			return
		}
		v := a.Views[sw.SessionID]
		if v == nil || v.Disposed || v.Loading || v.Truncating {
			return
		}
		a.clearSessionWindowInput(sw, nil)
		a.Bus.SendMessageToViewWithDelivery(v, false, text, atts, qs, deliver, later)
		if sw.Win != nil {
			sw.Win.Update(func() {})
		}
	})
	if async {
		return
	}
	sw.Expanding = false
	if syncErr != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: syncErr, Type: "error"})
		return
	}
	a.clearSessionWindowInput(sw, setText)
	a.Bus.SendMessageToViewWithDelivery(view, false, syncText, atts, qs, syncDeliver, later)
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}
