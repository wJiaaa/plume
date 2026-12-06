// entry.go 定义 windows 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package windows

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/desktop/bridge"
	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义多窗口（独立会话窗、独立面板窗）与会话面板持久化所需的最小跨大域回调契约。
type Host struct {
	Bridge   *bridge.Host
	Overlays *overlays.Host

	ActiveSkinOverride               func() *theme.SkinOverride
	ApplySessionProjectForClear      func(sessionID string)
	BuildBackdropLayer               func(c *ui.Context, p theme.Palette, scope string)
	BuildChatPaneFor                 func(c *ui.Context, p theme.Palette, cp *state.ChatPane)
	BuildChatTitleControlFor         func(c *ui.Context, p theme.Palette, sessionID string, cp *state.ChatPane)
	BuildComposerFor                 func(c *ui.Context, p theme.Palette, cp *state.ChatPane)
	BuildSinglePanelTabContent       func(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenTermW float32)
	BuildSkinStudioDialogs           func(c *ui.Context, p theme.Palette)
	CleanupPanelTab                  func(tab *state.PanelTab)
	ClearComposerDraft               func(setText func(string))
	DisposeSessionView               func(view *state.SessionView)
	EffectiveDarkTarget              func(c *ui.Context) bool
	ExecuteCompactForSession         func(sessionID, note string, clearDraft func(), pushToast func(ui.Toast))
	ExpandComposerForSessionAsync    func(sessionID, raw string, onDone func(text string, deliver commands.Delivery, errMsg string)) (syncText string, syncDeliver commands.Delivery, syncErr string, async bool)
	HasSkinStudioDialog              func() bool
	LoadFilePreview                  func(st *state.PreviewPanelState)
	ModelForSession                  func(sessionID string) (state.ComposerModel, bool)
	ObserveSelectionQuotePopoutInput func(sw *state.SessionPopoutWindow, ev ui.InputEvent)
	OnWorkspaceChanged               func()
	OpenCommandsSettings             func()
	OpenSession                      func(sessionID string)
	PanelTabHasGitDialog             func(tab *state.PanelTab) bool
	PanelTabIcon                     func(tab *state.PanelTab) *ui.SVG
	PanelTabLabel                    func(tab *state.PanelTab) string
	PanelTabLabelFor                 func(tab *state.PanelTab, m locales.Messages) string
	PanelTabNeedsCloseConfirm        func(tab *state.PanelTab) bool
	PreviewRelPath                   func(clean string) string
	RebindFilesPanel                 func(st *state.FilesPanelState, cwd string, extra []string, force bool)
	RefreshGitPanel                  func(st *state.GitPanelState)
	RefreshPreviewIfChanged          func(st *state.PreviewPanelState)
	ResetPanelHeaderTransient        func()
	ResolvedDarkTarget               func(c *ui.Context) bool
	ResolvedThemePalette             func(c *ui.Context) theme.Palette
	SaveCurrentDraft                 func()
	SendMessageToViewWithDelivery    func(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote, deliver commands.Delivery, later bool)
	SessionTitleByID                 func(id string) string
	ShowSession                      func(sessionID string)
	StartTerminal                    func(tab *state.PanelTab)
	TogglePlanModeFor                func(c *ui.Context, sessionID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

func BuildPanelWindowView(a *state.App, h *Host, c *ui.Context, pw *state.PanelPopoutWindow) {
	(&view{App: a, host: h.orEmpty()}).buildPanelWindowView(c, pw)
}

func BuildSessionWindowView(a *state.App, h *Host, c *ui.Context, sw *state.SessionPopoutWindow) {
	(&view{App: a, host: h.orEmpty()}).buildSessionWindowView(c, sw)
}

func CleanupSessionPanels(a *state.App, h *Host, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).cleanupSessionPanels(sessionID)
}

func CloseAllSessionTerminals(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).closeAllSessionTerminals()
}

func ClosePanelWindow(a *state.App, h *Host, pw *state.PanelPopoutWindow, cleanup bool) {
	(&view{App: a, host: h.orEmpty()}).closePanelWindow(pw, cleanup)
}

func CloseSessionWindow(a *state.App, sessionID string) {
	(&view{App: a}).closeSessionWindow(sessionID)
}

func DockPanelWindow(a *state.App, h *Host, pw *state.PanelPopoutWindow) {
	(&view{App: a, host: h.orEmpty()}).dockPanelWindow(pw)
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

func OnSessionArchivedOrDeleted(a *state.App, h *Host, sessionID string, deleted bool, wasArchived bool) {
	(&view{App: a, host: h.orEmpty()}).onSessionArchivedOrDeleted(sessionID, deleted, wasArchived)
}

func OpenSessionWindow(a *state.App, h *Host, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).openSessionWindow(sessionID)
}

func PanelStateForSave(a *state.App, open bool, width float32, tabs []*state.PanelTab, activeID int) state.SavedPanelState {
	return (&view{App: a}).panelStateForSave(open, width, tabs, activeID)
}

func PopoutPanelTab(a *state.App, h *Host, c *ui.Context, tabID int) {
	(&view{App: a, host: h.orEmpty()}).popoutPanelTab(c, tabID)
}

func PushDraftToSessionWindow(a *state.App, sessionID, text string) {
	(&view{App: a}).pushDraftToSessionWindow(sessionID, text)
}

// SubmitPopoutComposer 按会话 ID 派发独立会话窗口的斜杠命令展开与消息提交。
func SubmitPopoutComposer(a *state.App, h *Host, sessionID, raw string, later bool, setText func(string)) {
	(&view{App: a, host: h.orEmpty()}).submitPopoutComposer(sessionID, raw, later, setText)
}

// SubmitSessionWindowComposer 处理独立会话窗口的斜杠命令展开与消息提交。
func SubmitSessionWindowComposer(a *state.App, h *Host, sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	(&view{App: a, host: h.orEmpty()}).submitSessionWindowComposer(sw, raw, later, setText)
}

func RestoreSessionPanelState(a *state.App, h *Host, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).restoreSessionPanelState(sessionID)
}

// PreserveSplitPanelOpenState 在双分屏形态下稳定右侧单面板的展开态：
// 进入分屏时只要原会话或新分屏会话任一打开面板就保持展开；分屏内切焦或切换会话时延续切换前的开合态，
// 避免两屏面板开合态不同导致切焦时右侧面板反复开关跳动；保持展开且目标会话无标签时补齐「开始」页。
func PreserveSplitPanelOpenState(a *state.App, prevOpen, enteringSplit bool) {
	if a == nil {
		return
	}
	wantOpen := prevOpen
	if enteringSplit {
		wantOpen = prevOpen || a.Panels.PanelOpen
	}
	a.Panels.PanelOpen = wantOpen
	a.Panels.PanelHeader.Maximized = false
	if !wantOpen {
		return
	}
	if a.ActivePanelTab() == nil {
		a.Panels.NextPanelTabID++
		tab := &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelStart}
		a.Panels.PanelTabs = []*state.PanelTab{tab}
		a.Panels.ActivePanelTabID = tab.Id
	}
}

func SaveCurrentSessionPanelState(a *state.App) {
	(&view{App: a}).saveCurrentSessionPanelState()
}

func SendToSession(a *state.App, h *Host, sessionID, text string) {
	(&view{App: a, host: h.orEmpty()}).sendToSession(sessionID, text)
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
