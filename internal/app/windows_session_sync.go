// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭、斜杠命令提交与可见性判定。
package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/locales"
)

type sessionWindowArgHintCache struct {
	key     string
	loading bool
	at      time.Time
	cmds    []commands.DiskCommand
}

func (a *app) drainPopoutToasts(pending *[]ui.Toast) {
	if pending == nil || len(*pending) == 0 {
		return
	}
	toasts := append([]ui.Toast(nil), (*pending)...)
	*pending = (*pending)[:0]
	for _, t := range toasts {
		a.enqueueToast(t)
	}
}

func (a *app) syncSessionWindowDraft(sw *sessionPopoutWindow) {
	if sw == nil || sw.sessionID == "" {
		return
	}
	sw.inputDirty = false
	if a.drafts == nil {
		a.drafts = map[string]sessionDraft{}
	}
	cur := a.drafts[sw.sessionID]
	if a.currentID == sw.sessionID {
		atts := make([]pendingAttachment, len(a.attachments))
		copy(atts, a.attachments)
		qs := make([]draftQuote, len(a.quotes))
		copy(qs, a.quotes)
		cur.attachments = atts
		cur.quotes = qs
	}
	cur.text = sw.input
	if cur.text == "" && len(cur.attachments) == 0 && len(cur.quotes) == 0 {
		delete(a.drafts, sw.sessionID)
		if entry := a.sessionUIStore[sw.sessionID]; entry != nil {
			entry.draft = sessionDraft{}
		}
	} else {
		a.drafts[sw.sessionID] = cur
		a.sessionUIEntryFor(sw.sessionID).draft = cur
	}
	if a.currentID == sw.sessionID && a.input != sw.input {
		a.input = sw.input
		a.pendingDraft = sw.input
		a.pendingDraftSet = true
		a.pendingDraftFromPopout = true
		if a.update != nil {
			a.update(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *app) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.sessionWindows == nil {
		return
	}
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing || sw.input == text {
		return
	}
	sw.input = text
	sw.pendingDraft = text
	sw.pendingDraftSet = true
	sw.pendingDraftFromMain = true
	sw.inputDirty = false
	if sw.win != nil {
		sw.win.Update(func() {})
	}
}

func (a *app) closeSessionWindow(sessionID string) {
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing {
		return
	}
	if sw.inputDirty {
		a.syncSessionWindowDraft(sw)
	}
	a.drainPopoutToasts(&sw.pendingToasts)
	sw.closing = true
	delete(a.sessionWindows, sessionID)
	if sw.win != nil {
		sw.win.Close()
	}
}

func (a *app) sendToSession(sessionID, text string) {
	if sessionID == "" {
		return
	}
	view := a.views[sessionID]
	if view == nil || view.disposed {
		return
	}
	a.sendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

func (a *app) pushSessionWindowToast(sw *sessionPopoutWindow, t ui.Toast) {
	if sw == nil {
		return
	}
	sw.pendingToasts = append(sw.pendingToasts, t)
	if sw.win != nil {
		sw.win.Update(func() {})
	}
}

func (a *app) clearSessionWindowInput(sw *sessionPopoutWindow, setText func(string)) {
	if sw == nil {
		return
	}
	if setText != nil {
		setText("")
	} else {
		sw.pendingDraft = ""
		sw.pendingDraftSet = true
	}
	sw.input = ""
	sw.inputDirty = true
	a.syncSessionWindowDraft(sw)
}

func (a *app) executeSessionWindowClear(sw *sessionPopoutWindow, rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if strings.TrimSpace(rest) != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: m.CmdNoArgs(), Type: "warning"})
		return false
	}
	a.clearSessionWindowInput(sw, setText)
	a.applySessionProjectForClear(sw.sessionID)
	delete(a.drafts, "")
	if entry := a.sessionUIStore[""]; entry != nil {
		entry.draft = sessionDraft{}
	}
	a.disposeSessionView(a.draft)
	a.draft = nil
	a.syncKeepAwake()
	if a.currentID == "" {
		a.clearComposerDraft(nil)
		a.showSession("")
		a.onWorkspaceChanged()
	} else {
		a.openSession("")
	}
	if a.update != nil {
		a.update(func() {})
	}
	if a.focusMainWindow != nil {
		a.focusMainWindow()
	}
	return true
}

func (a *app) executeSessionWindowManage(sw *sessionPopoutWindow, rest string, setText func(string)) bool {
	m := locales.In(i18n.Locale())
	if strings.TrimSpace(rest) != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: m.CmdNoArgs(), Type: "error"})
		return false
	}
	a.clearSessionWindowInput(sw, setText)
	a.openCommandsSettings()
	if a.update != nil {
		a.update(func() {})
	}
	if a.focusMainWindow != nil {
		a.focusMainWindow()
	}
	return true
}

func (a *app) finishAsyncSessionWindowSend(sw *sessionPopoutWindow, extKey, initialInput string, later bool, res composerExpandResult) {
	sw.expanding = false
	if res.scanned {
		a.applyScannedLocalExtensions(extKey, res.cmds, res.skills)
	}
	if sw.closing {
		return
	}
	if res.errMsg != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: res.errMsg, Type: "error"})
		return
	}
	if sw.input != initialInput {
		return
	}
	view := a.views[sw.sessionID]
	if view == nil || view.disposed || view.loading || view.truncating {
		return
	}
	a.clearSessionWindowInput(sw, nil)
	a.sendMessageToViewWithDelivery(view, false, res.text, nil, nil, res.deliver, later)
	if sw.win != nil {
		sw.win.Update(func() {})
	}
}

// submitSessionWindowComposer 处理独立会话窗发送：内置 /clear、/commands 免模型校验，自定义命令按会话工作区现读展开并支持 steer/排队。
func (a *app) submitSessionWindowComposer(sw *sessionPopoutWindow, raw string, later bool, setText func(string)) {
	if sw == nil || sw.sessionID == "" {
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
		}
	}
	if sw.expanding {
		return
	}
	view := a.views[sw.sessionID]
	if view == nil || view.disposed || view.loading || view.truncating {
		return
	}
	if _, ok := a.modelForSession(sw.sessionID); !ok || a.agent == nil {
		return
	}

	snap, needsIO := a.captureComposerExpandSnapshotForSession(sw.sessionID, raw)
	if needsIO && a.update != nil {
		sw.expanding = true
		initialInput := sw.input
		savedRaw := raw
		update := a.update
		go func() {
			res := expandComposerTextWithSnapshot(savedRaw, snap)
			update(func() {
				a.finishAsyncSessionWindowSend(sw, snap.extKey, initialInput, later, res)
			})
		}()
		return
	}
	res := expandComposerTextWithSnapshot(raw, snap)
	if res.scanned {
		a.applyScannedLocalExtensions(snap.extKey, res.cmds, res.skills)
	}
	if res.errMsg != "" {
		a.pushSessionWindowToast(sw, ui.Toast{Title: res.errMsg, Type: "error"})
		return
	}
	a.clearSessionWindowInput(sw, setText)
	a.sendMessageToViewWithDelivery(view, false, res.text, nil, nil, res.deliver, later)
	if sw.win != nil {
		sw.win.Update(func() {})
	}
}

func (a *app) sessionWindowCommandArgHint(sw *sessionPopoutWindow, m locales.Messages) (string, string, bool) {
	if sw == nil {
		return "", "", false
	}
	cwd := a.sessionCWD(sw.sessionID)
	wantKey := cwd + "\x00" + a.dataDir
	cmds := sw.argHint.cmds
	loaded := sw.argHint.key == wantKey && !sw.argHint.at.IsZero()
	if a.ac.extCacheKey == wantKey && !a.ac.extCacheAt.IsZero() {
		cmds = a.ac.commands
		loaded = true
	}
	invName, cmdName, argHint, hasHint := resolveCommandArgHint(m, sw.input, cmds)
	if invName == "" {
		return "", "", false
	}
	if invName != "clear" && invName != "commands" && !loaded &&
		!(sw.argHint.loading && sw.argHint.key == wantKey) && a.update != nil {
		sw.argHint.key = wantKey
		sw.argHint.loading = true
		dataDir, update := a.dataDir, a.update
		go func() {
			scanned := discoverLocalCommands(cwd, dataDir)
			update(func() {
				if sw.closing || a.sessionCWD(sw.sessionID)+"\x00"+a.dataDir != wantKey {
					return
				}
				sw.argHint.key = wantKey
				sw.argHint.loading = false
				sw.argHint.at = time.Now()
				sw.argHint.cmds = scanned
				if sw.win != nil {
					sw.win.Update(func() {})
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

func (a *app) isSessionVisible(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if a.currentID == sessionID {
		return true
	}
	if a.sessionWindows != nil && a.sessionWindows[sessionID] != nil {
		return true
	}
	return false
}

func (a *app) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *app) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if sessionID == "" {
		return
	}
	if sw := a.sessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
