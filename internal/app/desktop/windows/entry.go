// entry.go 定义 windows 原子业务包的控制器视图壳与对外公开入口。
package windows

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

type view struct {
	*state.App
}

func BuildPanelWindowView(a *state.App, c *ui.Context, pw *state.PanelPopoutWindow) {
	(&view{App: a}).buildPanelWindowView(c, pw)
}

func BuildSessionWindowView(a *state.App, c *ui.Context, sw *state.SessionPopoutWindow) {
	(&view{App: a}).buildSessionWindowView(c, sw)
}

func CleanupSessionPanels(a *state.App, sessionID string) {
	(&view{App: a}).cleanupSessionPanels(sessionID)
}

func CloseAllSessionTerminals(a *state.App) {
	(&view{App: a}).closeAllSessionTerminals()
}

func ClosePanelWindow(a *state.App, pw *state.PanelPopoutWindow, cleanup bool) {
	(&view{App: a}).closePanelWindow(pw, cleanup)
}

func CloseSessionWindow(a *state.App, sessionID string) {
	(&view{App: a}).closeSessionWindow(sessionID)
}

func DockPanelWindow(a *state.App, pw *state.PanelPopoutWindow) {
	(&view{App: a}).dockPanelWindow(pw)
}

func HasFocusedPopoutWindow(a *state.App) bool {
	return (&view{App: a}).hasFocusedPopoutWindow()
}

func IsSessionHighlightedInSidebar(a *state.App, sessionID string) bool {
	return (&view{App: a}).isSessionHighlightedInSidebar(sessionID)
}

func IsSessionVisible(a *state.App, sessionID string) bool {
	return (&view{App: a}).isSessionVisible(sessionID)
}

func MigrateDraftPanelState(a *state.App, newSessionID string) {
	(&view{App: a}).migrateDraftPanelState(newSessionID)
}

func NotifyPopoutWindows(a *state.App) {
	(&view{App: a}).notifyPopoutWindows()
}

func OnSessionArchivedOrDeleted(a *state.App, sessionID string, deleted bool, wasArchived bool) {
	(&view{App: a}).onSessionArchivedOrDeleted(sessionID, deleted, wasArchived)
}

func OpenSessionWindow(a *state.App, sessionID string) {
	(&view{App: a}).openSessionWindow(sessionID)
}

func PanelStateForSave(a *state.App, open bool, width float32, tabs []*state.PanelTab, activeID int) state.SavedPanelState {
	return (&view{App: a}).panelStateForSave(open, width, tabs, activeID)
}

func PopoutPanelTab(a *state.App, c *ui.Context, tabID int) {
	(&view{App: a}).popoutPanelTab(c, tabID)
}

func PushDraftToSessionWindow(a *state.App, sessionID, text string) {
	(&view{App: a}).pushDraftToSessionWindow(sessionID, text)
}

// SubmitPopoutComposer 按会话 ID 派发独立会话窗口的斜杠命令展开与消息提交。
func SubmitPopoutComposer(a *state.App, sessionID, raw string, later bool, setText func(string)) {
	(&view{App: a}).submitPopoutComposer(sessionID, raw, later, setText)
}

// SubmitSessionWindowComposer 处理独立会话窗口的斜杠命令展开与消息提交。
func SubmitSessionWindowComposer(a *state.App, sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	(&view{App: a}).submitSessionWindowComposer(sw, raw, later, setText)
}

func RestoreSessionPanelState(a *state.App, sessionID string) {
	(&view{App: a}).restoreSessionPanelState(sessionID)
}

func SaveCurrentSessionPanelState(a *state.App) {
	(&view{App: a}).saveCurrentSessionPanelState()
}

func SendToSession(a *state.App, sessionID, text string) {
	(&view{App: a}).sendToSession(sessionID, text)
}

func SyncCurrentSessionPanelPersistence(a *state.App) {
	(&view{App: a}).syncCurrentSessionPanelPersistence()
}

func SyncSessionWindowDraft(a *state.App, sw *state.SessionPopoutWindow) {
	(&view{App: a}).syncSessionWindowDraft(sw)
}

// SyncSessionWindowDraftByID 按会话 ID 标记并同步独立会话窗口草稿回写至共享草稿池与主窗口。
func SyncSessionWindowDraftByID(a *state.App, sessionID string) {
	(&view{App: a}).syncSessionWindowDraftByID(sessionID)
}
