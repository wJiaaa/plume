// inline_edit.go 负责用户消息气泡原地编辑提交：同步/异步命令与引用展开、@session 授权、退编辑态与截断重发编排。
package turnctl

import (
	"strings"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
)

// SubmitInlineEdit 在 UI 主线程提交指定窗格用户消息气泡的原地编辑：
// 先锁定目标会话并退出原地编辑态，再执行同步/异步补全展开、@session 授权与截断重发（含文件变更确认）。
func (t *Controller) SubmitInlineEdit(cp *pane.ChatPane, msg *statetranscript.ChatMessage) {
	if t == nil || t.App == nil || msg == nil {
		return
	}
	a := t.App
	sid := a.ActiveSessionID()
	if cp != nil && cp.SessionID != "" {
		sid = cp.SessionID
	}
	rawEdited := strings.TrimSpace(msg.InlineEditDraft)
	dispatchSubmit := func(expanded string) {
		msg.InlineEditDraft = expanded
		if rawEdited != "" && strings.Contains(rawEdited, "@session:") {
			t.GrantPeerSessionsFromRaw(sid, rawEdited)
		}
		sessionops.SubmitInlineEditFor(a, sid, msg, func(app *state.App, targetSID string, m *statetranscript.ChatMessage, edited string, fb sessionops.TruncateAndRunFn) {
			turnhost.RequestEditResendWithFilesFor(app, t.TurnHost, targetSID, m, edited, fb)
		}, t.TruncateAndRunTurn)
	}
	if rawEdited == "" {
		dispatchSubmit("")
		return
	}
	// 提交前退出原地编辑态，避免异步读取磁盘技能或引用会话期间重复触发提交。
	msg.InlineEditing = false
	msg.InlineEditDraft = ""
	if sig := a.ViewSignal(sid, a.ViewForPane(cp)); sig != nil {
		sig.BumpMeta()
	}
	syncText, _, syncErr, async := chatcomposer.ExpandComposerForSessionAsync(a, sid, rawEdited, func(text string, _ commands.Delivery, errMsg string) {
		if errMsg != "" {
			a.PushToast(ui.Toast{Title: errMsg, Type: "error"})
			return
		}
		dispatchSubmit(text)
	})
	if async {
		return
	}
	if syncErr != "" {
		a.PushToast(ui.Toast{Title: syncErr, Type: "error"})
		return
	}
	dispatchSubmit(syncText)
}
