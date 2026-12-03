// compat_bridge_desktop_test.go 供 shell 整合回归测试直接访问 desktop 垂直原子域入口（仅测试编译，不进入生产包）。
package shell

import (
	"github.com/egoist/mygo/ui"
	subdesktopbridge "plume/internal/app/desktop/bridge"
	subdesktopmedia "plume/internal/app/desktop/media"
	subdesktopoverlays "plume/internal/app/desktop/overlays"
	subdesktopupdater "plume/internal/app/desktop/updater"
	subdesktopwindows "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildWindowsCaptionButtons(c *ui.Context, p theme.Palette, h float32) {
	a.ensureBus()
	subdesktopbridge.BuildWindowsCaptionButtons(&a.App, c, p, h)
}
func (a *app) buildWindowsCaptionButtonsFor(c *ui.Context, p theme.Palette, h float32, keyPrefix string, dimmed bool, onMin, onMax, onClose func()) {
	a.ensureBus()
	subdesktopbridge.BuildWindowsCaptionButtonsFor(&a.App, c, p, h, keyPrefix, dimmed, onMin, onMax, onClose)
}
func (a *app) changeLocale(tag string) { a.ensureBus(); subdesktopbridge.ChangeLocale(&a.App, tag) }
func (a *app) currentChosenLocale() string {
	a.ensureBus()
	return subdesktopbridge.CurrentChosenLocale(&a.App)
}
func (a *app) dispatchFileDrop(paths []string, x, y float32) {
	a.ensureBus()
	subdesktopbridge.DispatchFileDrop(&a.App, paths, x, y)
}
func (a *app) hasBlockingNavModal(allowSettings, allowCmdK bool) bool {
	a.ensureBus()
	return subdesktopbridge.HasBlockingNavModal(&a.App, allowSettings, allowCmdK)
}
func (a *app) hasModalBackdropOpen() bool {
	a.ensureBus()
	return subdesktopbridge.HasModalBackdropOpen(&a.App)
}
func (a *app) toggleSidebarClean() { a.ensureBus(); subdesktopbridge.ToggleSidebarClean(&a.App) }

var bindPopoutWindowCaptionActions = subdesktopbridge.BindPopoutWindowCaptionActions
var buildApplicationMenuFor = subdesktopbridge.BuildApplicationMenuFor

type desktopBridge = subdesktopbridge.DesktopBridge

var parseDeepLinkSessionID = subdesktopbridge.ParseDeepLinkSessionID
var quotePathsForShell = subdesktopbridge.QuotePathsForShell
var recentSessionsForTray = subdesktopbridge.RecentSessionsForTray
var setupDesktopBridge = subdesktopbridge.SetupDesktopBridge

func (a *app) forgetSessionScratchAsync(ids ...string) {
	a.ensureBus()
	subdesktopmedia.ForgetSessionScratchAsync(&a.App, ids...)
}
func (a *app) garbageCollectMediaAsync() {
	a.ensureBus()
	subdesktopmedia.GarbageCollectMediaAsync(&a.App)
}
func (a *app) loadFileAttachment(path string) (state.PendingAttachment, error) {
	a.ensureBus()
	return subdesktopmedia.LoadFileAttachment(&a.App, path)
}
func (a *app) mediaBitmapState(relOrAbs string) (bmp *ui.Bitmap, loading bool) {
	a.ensureBus()
	return subdesktopmedia.MediaBitmapState(&a.App, relOrAbs)
}
func (a *app) mediaDir() string { a.ensureBus(); return subdesktopmedia.MediaDir(&a.App) }
func (a *app) mediaThumbBitmapState(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool) {
	a.ensureBus()
	return subdesktopmedia.MediaThumbBitmapState(&a.App, relPath, maxSide)
}
func (a *app) openMarkdownImageLightbox(cwd string, msgID int, clickedDest, clickedAlt string) {
	a.ensureBus()
	subdesktopmedia.OpenMarkdownImageLightbox(&a.App, cwd, msgID, clickedDest, clickedAlt)
}
func (a *app) pruneOrphanScratchAsync() {
	a.ensureBus()
	subdesktopmedia.PruneOrphanScratchAsync(&a.App)
}
func (a *app) saveImageAttachment(name string, raw []byte, mediaType string) (state.PendingAttachment, error) {
	a.ensureBus()
	return subdesktopmedia.SaveImageAttachment(&a.App, name, raw, mediaType)
}

var composeOutgoingPayload = subdesktopmedia.ComposeOutgoingPayload
var composeOutgoingPayloadWithQuotes = subdesktopmedia.ComposeOutgoingPayloadWithQuotes

const maxImageAttachmentBytes = subdesktopmedia.MaxImageAttachmentBytes
const mediaThumbLargeMax = subdesktopmedia.MediaThumbLargeMax

var mediaThumbPath = subdesktopmedia.MediaThumbPath

const mediaThumbSmallMax = subdesktopmedia.MediaThumbSmallMax

var writeFileAtomic = subdesktopmedia.WriteFileAtomic

func (a *app) buildGlobalOverlays(c *ui.Context, p theme.Palette, drawerTop float32) {
	a.ensureBus()
	subdesktopoverlays.BuildGlobalOverlays(&a.App, c, p, drawerTop)
}
func (a *app) buildToastViewportAt(c *ui.Context, p theme.Palette, topPad float32) {
	a.ensureBus()
	subdesktopoverlays.BuildToastViewportAt(&a.App, c, p, topPad)
}
func (a *app) cmdKEntries(m locales.Messages, query string) []subdesktopoverlays.CmdKEntry {
	a.ensureBus()
	return subdesktopoverlays.CmdKEntries(&a.App, m, query)
}
func (a *app) notificationEntries(m locales.Messages, p theme.Palette) []subdesktopoverlays.NotificationEntry {
	a.ensureBus()
	return subdesktopoverlays.NotificationEntries(&a.App, m, p)
}
func (a *app) openSingleMarkdownImageLightbox(root, path, title string) {
	a.ensureBus()
	subdesktopoverlays.OpenSingleMarkdownImageLightbox(&a.App, root, path, title)
}
func (a *app) buildEnvironmentCard(c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
	a.ensureBus()
	subdesktopoverlays.BuildEnvironmentCard(&a.App, c, sv, width, p)
}
func (a *app) buildEnvironmentToggle(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subdesktopoverlays.BuildEnvironmentToggle(&a.App, c, p)
}
func (a *app) openContentImagesLightbox(c *ui.Context, imgs []llm.Content, index int) {
	a.ensureBus()
	subdesktopoverlays.OpenContentImagesLightbox(&a.App, c, imgs, index)
}
func (a *app) inlineImageBitmapState(data string) (*ui.Bitmap, bool) {
	a.ensureBus()
	return subdesktopoverlays.InlineImageBitmapState(&a.App, data)
}
func (a *app) toggleCmdK(c *ui.Context) { a.ensureBus(); subdesktopoverlays.ToggleCmdK(&a.App, c) }
func (a *app) unreadNotificationCount() int {
	a.ensureBus()
	return subdesktopoverlays.UnreadNotificationCount(&a.App)
}
func (a *app) appVersionString() string {
	a.ensureBus()
	return subdesktopupdater.AppVersionString(&a.App)
}
func (a *app) checkForUpdates(manual bool) {
	a.ensureBus()
	subdesktopupdater.CheckForUpdates(&a.App, manual)
}
func (a *app) hasUpdateIndicator() bool {
	a.ensureBus()
	return subdesktopupdater.HasUpdateIndicator(&a.App)
}
func (a *app) installPendingUpdate() { a.ensureBus(); subdesktopupdater.InstallPendingUpdate(&a.App) }
func (a *app) isOpenAtLogin() bool   { a.ensureBus(); return subdesktopupdater.IsOpenAtLogin(&a.App) }
func (a *app) openAboutAndCheckUpdates() {
	a.ensureBus()
	subdesktopupdater.OpenAboutAndCheckUpdates(&a.App)
}
func (a *app) relaunchForUpdate() { a.ensureBus(); subdesktopupdater.RelaunchForUpdate(&a.App) }
func (a *app) toggleOpenAtLogin(enabled bool) {
	a.ensureBus()
	subdesktopupdater.ToggleOpenAtLogin(&a.App, enabled)
}
func (a *app) updateProgressRatio() float32 {
	a.ensureBus()
	return subdesktopupdater.UpdateProgressRatio(&a.App)
}

type mygoUpdaterAdapter = subdesktopupdater.MygoUpdaterAdapter

func (a *app) startAutoUpdateLoop(stopCh <-chan struct{}) {
	a.ensureBus()
	subdesktopupdater.StartAutoUpdateLoop(&a.App, stopCh)
}
func (a *app) buildPanelWindowView(c *ui.Context, pw *state.PanelPopoutWindow) {
	a.ensureBus()
	subdesktopwindows.BuildPanelWindowView(&a.App, c, pw)
}
func (a *app) buildSessionWindowView(c *ui.Context, sw *state.SessionPopoutWindow) {
	a.ensureBus()
	subdesktopwindows.BuildSessionWindowView(&a.App, c, sw)
}
func (a *app) cleanupSessionPanels(sessionID string) {
	a.ensureBus()
	subdesktopwindows.CleanupSessionPanels(&a.App, sessionID)
}
func (a *app) closeAllSessionTerminals() {
	a.ensureBus()
	subdesktopwindows.CloseAllSessionTerminals(&a.App)
}
func (a *app) closePanelWindow(pw *state.PanelPopoutWindow, cleanup bool) {
	a.ensureBus()
	subdesktopwindows.ClosePanelWindow(&a.App, pw, cleanup)
}
func (a *app) closeSessionWindow(sessionID string) {
	a.ensureBus()
	subdesktopwindows.CloseSessionWindow(&a.App, sessionID)
}
func (a *app) dockPanelWindow(pw *state.PanelPopoutWindow) {
	a.ensureBus()
	subdesktopwindows.DockPanelWindow(&a.App, pw)
}
func (a *app) hasFocusedPopoutWindow() bool {
	a.ensureBus()
	return subdesktopwindows.HasFocusedPopoutWindow(&a.App)
}
func (a *app) isSessionHighlightedInSidebar(sessionID string) bool {
	a.ensureBus()
	return subdesktopwindows.IsSessionHighlightedInSidebar(&a.App, sessionID)
}
func (a *app) isSessionVisible(sessionID string) bool {
	a.ensureBus()
	return subdesktopwindows.IsSessionVisible(&a.App, sessionID)
}
func (a *app) migrateDraftPanelState(newSessionID string) {
	a.ensureBus()
	subdesktopwindows.MigrateDraftPanelState(&a.App, newSessionID)
}
func (a *app) notifyPopoutWindows() { a.ensureBus(); subdesktopwindows.NotifyPopoutWindows(&a.App) }
func (a *app) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	a.ensureBus()
	subdesktopwindows.OnSessionArchivedOrDeleted(&a.App, sessionID, deleted, wasArchived)
}
func (a *app) openSessionWindow(sessionID string) {
	a.ensureBus()
	subdesktopwindows.OpenSessionWindow(&a.App, sessionID)
}
func (a *app) panelStateForSave(open bool, width float32, tabs []*state.PanelTab, activeID int) state.SavedPanelState {
	a.ensureBus()
	return subdesktopwindows.PanelStateForSave(&a.App, open, width, tabs, activeID)
}
func (a *app) popoutPanelTab(c *ui.Context, tabID int) {
	a.ensureBus()
	subdesktopwindows.PopoutPanelTab(&a.App, c, tabID)
}
func (a *app) pushDraftToSessionWindow(sessionID, text string) {
	a.ensureBus()
	subdesktopwindows.PushDraftToSessionWindow(&a.App, sessionID, text)
}
func (a *app) sessionWindowCommandArgHint(sw *state.SessionPopoutWindow, m locales.Messages) (string, string, bool) {
	a.ensureBus()
	return subdesktopwindows.SessionWindowCommandArgHint(&a.App, sw, m)
}
func (a *app) submitSessionWindowComposer(sw *state.SessionPopoutWindow, raw string, later bool, setText func(string)) {
	a.ensureBus()
	subdesktopwindows.SubmitSessionWindowComposer(&a.App, sw, raw, later, setText)
}
func (a *app) restoreSessionPanelState(sessionID string) {
	a.ensureBus()
	subdesktopwindows.RestoreSessionPanelState(&a.App, sessionID)
}
func (a *app) saveCurrentSessionPanelState() {
	a.ensureBus()
	subdesktopwindows.SaveCurrentSessionPanelState(&a.App)
}
func (a *app) sendToSession(sessionID, text string) {
	a.ensureBus()
	subdesktopwindows.SendToSession(&a.App, sessionID, text)
}
func (a *app) syncCurrentSessionPanelPersistence() {
	a.ensureBus()
	subdesktopwindows.SyncCurrentSessionPanelPersistence(&a.App)
}
func (a *app) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	a.ensureBus()
	subdesktopwindows.SyncSessionWindowDraft(&a.App, sw)
}

var defaultPopoutWindowFactory = subdesktopwindows.DefaultPopoutWindowFactory
