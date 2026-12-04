// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭、斜杠命令提交与可见性判定。
package windows

import (
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func (a *view) drainPopoutToasts(pending *[]ui.Toast) {
	if pending == nil || len(*pending) == 0 {
		return
	}
	toasts := append([]ui.Toast(nil), (*pending)...)
	*pending = (*pending)[:0]
	for _, t := range toasts {
		a.EnqueueToast(t)
	}
}

func (a *view) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	sw.InputDirty = false
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	cur := a.Drafts[sw.SessionID]
	if a.CurrentID == sw.SessionID {
		atts := make([]state.PendingAttachment, len(a.Attachments))
		copy(atts, a.Attachments)
		qs := make([]state.DraftQuote, len(a.Quotes))
		copy(qs, a.Quotes)
		cur.Attachments = atts
		cur.Quotes = qs
	}
	cur.Text = sw.Input
	if cur.Text == "" && len(cur.Attachments) == 0 && len(cur.Quotes) == 0 {
		delete(a.Drafts, sw.SessionID)
		if entry := a.SessionUIStore[sw.SessionID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	} else {
		a.Drafts[sw.SessionID] = cur
		a.SessionUIEntryFor(sw.SessionID).Draft = cur
	}
	if a.CurrentID == sw.SessionID && a.Input != sw.Input {
		a.Input = sw.Input
		a.PendingDraft = sw.Input
		a.PendingDraftSet = true
		a.PendingDraftFromPopout = true
		if a.Update != nil {
			a.Update(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.SessionWindows == nil {
		return
	}
	sw := a.SessionWindows[sessionID]
	if sw == nil || sw.Closing || sw.Input == text {
		return
	}
	sw.Input = text
	sw.PendingDraft = text
	sw.PendingDraftSet = true
	sw.PendingDraftFromMain = true
	sw.InputDirty = false
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

func (a *view) closeSessionWindow(sessionID string) {
	sw := a.SessionWindows[sessionID]
	if sw == nil || sw.Closing {
		return
	}
	if sw.InputDirty {
		a.syncSessionWindowDraft(sw)
	}
	a.drainPopoutToasts(&sw.PendingToasts)
	sw.Closing = true
	delete(a.SessionWindows, sessionID)
	if sw.Win != nil {
		sw.Win.Close()
	}
}

func (a *view) sendToSession(sessionID, text string) {
	if sessionID == "" {
		return
	}
	view := a.Views[sessionID]
	if view == nil || view.Disposed {
		return
	}
	a.Bus.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

func (a *view) pushSessionWindowToast(sw *state.SessionPopoutWindow, t ui.Toast) {
	if sw == nil {
		return
	}
	sw.PendingToasts = append(sw.PendingToasts, t)
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

func (a *view) clearSessionWindowInput(sw *state.SessionPopoutWindow, setText func(string)) {
	if sw == nil {
		return
	}
	if setText != nil {
		setText("")
	} else {
		sw.PendingDraft = ""
		sw.PendingDraftSet = true
	}
	sw.Input = ""
	sw.InputDirty = true
	a.syncSessionWindowDraft(sw)
}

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
	})
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

// submitSessionWindowComposer 处理独立会话窗发送：内置 /clear、/commands、/compact 与 @compact 免模型校验，自定义命令按会话工作区现读展开并支持 steer/排队。
func (a *view) submitSessionWindowComposer(sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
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
		}
	}
	if trimmed == "@compact" || strings.HasPrefix(trimmed, "@compact ") || strings.HasPrefix(trimmed, "@compact\t") || strings.HasPrefix(trimmed, "@compact\n") {
		note := strings.TrimSpace(strings.TrimPrefix(trimmed, "@compact"))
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

	initialInput := sw.Input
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
		if sw.Input != initialInput {
			return
		}
		v := a.Views[sw.SessionID]
		if v == nil || v.Disposed || v.Loading || v.Truncating {
			return
		}
		a.clearSessionWindowInput(sw, nil)
		a.Bus.SendMessageToViewWithDelivery(v, false, text, nil, nil, deliver, later)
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
	a.Bus.SendMessageToViewWithDelivery(view, false, syncText, nil, nil, syncDeliver, later)
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

func (a *view) sessionWindowCommandArgHint(sw *state.SessionPopoutWindow, m locales.Messages) (string, string, bool) {
	if sw == nil {
		return "", "", false
	}
	cwd := a.SessionCWD(sw.SessionID)
	wantKey := cwd + "\x00" + a.DataDir
	cmds := sw.ArgHint.Cmds
	loaded := sw.ArgHint.Key == wantKey && !sw.ArgHint.At.IsZero()
	if a.Ac.ExtCacheKey == wantKey && !a.Ac.ExtCacheAt.IsZero() {
		cmds = a.Ac.Commands
		loaded = true
	}
	invName, cmdName, argHint, hasHint := kit.ResolveCommandArgHint(m, sw.Input, cmds)
	if invName == "" {
		return "", "", false
	}
	if invName != "clear" && invName != "commands" && invName != "compact" && !loaded &&
		!(sw.ArgHint.Loading && sw.ArgHint.Key == wantKey) && a.Update != nil {
		sw.ArgHint.Key = wantKey
		sw.ArgHint.Loading = true
		dataDir, update := a.DataDir, a.Update
		go func() {
			scanned := commands.LoadForWorkspace(dataDir, cwd).Commands
			update(func() {
				if sw.Closing || a.SessionCWD(sw.SessionID)+"\x00"+a.DataDir != wantKey {
					return
				}
				sw.ArgHint.Key = wantKey
				sw.ArgHint.Loading = false
				sw.ArgHint.At = time.Now()
				sw.ArgHint.Cmds = scanned
				if sw.Win != nil {
					sw.Win.Update(func() {})
				}
			})
		}()
	}
	if !hasHint {
		return "", "", false
	}
	return cmdName, argHint, true
}

// --- 会话可见性与侧栏高亮 ---

func (a *view) isSessionVisible(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if a.CurrentID == sessionID {
		return true
	}
	if a.SessionWindows != nil && a.SessionWindows[sessionID] != nil {
		return true
	}
	return false
}

func (a *view) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *view) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if sessionID == "" {
		return
	}
	if sw := a.SessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
