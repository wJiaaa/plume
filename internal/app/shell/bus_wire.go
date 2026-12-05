// bus_wire.go 在主应用壳层装配 state.Bus 跨大域回调槽，并提供懒装配兜底以兼容测试零值构造。
package shell

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/tokens/theme"
	"time"
)

func bind0(s *state.App, fn func(*state.App)) func()             { return func() { fn(s) } }
func bind0R[R any](s *state.App, fn func(*state.App) R) func() R { return func() R { return fn(s) } }
func bind0R2[R1, R2 any](s *state.App, fn func(*state.App) (R1, R2)) func() (R1, R2) {
	return func() (R1, R2) { return fn(s) }
}
func bind0R3[R1, R2, R3 any](s *state.App, fn func(*state.App) (R1, R2, R3)) func() (R1, R2, R3) {
	return func() (R1, R2, R3) { return fn(s) }
}
func bind1[A any](s *state.App, fn func(*state.App, A)) func(A) { return func(x A) { fn(s, x) } }
func bind1R[A, R any](s *state.App, fn func(*state.App, A) R) func(A) R {
	return func(x A) R { return fn(s, x) }
}
func bind1R2[A, R1, R2 any](s *state.App, fn func(*state.App, A) (R1, R2)) func(A) (R1, R2) {
	return func(x A) (R1, R2) { return fn(s, x) }
}
func bind2[A, B any](s *state.App, fn func(*state.App, A, B)) func(A, B) {
	return func(x A, y B) { fn(s, x, y) }
}
func bind2R[A, B, R any](s *state.App, fn func(*state.App, A, B) R) func(A, B) R {
	return func(x A, y B) R { return fn(s, x, y) }
}
func bind2R2[A, B, R1, R2 any](s *state.App, fn func(*state.App, A, B) (R1, R2)) func(A, B) (R1, R2) {
	return func(x A, y B) (R1, R2) { return fn(s, x, y) }
}
func bind3[A, B, C any](s *state.App, fn func(*state.App, A, B, C)) func(A, B, C) {
	return func(x A, y B, z C) { fn(s, x, y, z) }
}
func bind4[A, B, C, D any](s *state.App, fn func(*state.App, A, B, C, D)) func(A, B, C, D) {
	return func(x A, y B, z C, w D) { fn(s, x, y, z, w) }
}
func bindVar1[A any](s *state.App, fn func(*state.App, ...A)) func(...A) {
	return func(xs ...A) { fn(s, xs...) }
}

// ensureBus 确保状态总线已完成接线（含跳过 newApp 直接构造 &app{} 的测试场景）。
func (a *app) ensureBus() {
	if !a.Bus.Wired {
		a.wireBus()
	}
}

// wireBus 将主应用与各垂直原子业务包的跨大域动作绑定到 state.Bus。
func (a *app) wireBus() {
	a.Bus.Wired = true
	s := &a.App
	a.Bus.AddProjectFromDialog = bind0(s, sidebarproj.AddProjectFromDialog)
	a.Bus.RefreshGitStatusFor = bind2(s, sidebarproj.RefreshGitStatusFor)
	a.Bus.SyncCurrentSessionPanelPersistence = bind0(s, deskwin.SyncCurrentSessionPanelPersistence)
	a.Bus.NotifyPopoutWindows = bind0(s, deskwin.NotifyPopoutWindows)
	a.Bus.ClosePanelWindow = bind2(s, deskwin.ClosePanelWindow)
	a.Bus.PopoutPanelTab = bind2(s, deskwin.PopoutPanelTab)
	a.Bus.PlumeEditorTheme = bind2R(s, chatmd.PlumeEditorTheme)
	a.Bus.ReplyMarkdownTheme = bind1R(s, chatmd.ReplyMarkdownTheme)
	a.Bus.ConfigureDocumentMarkdownOptions = bind4(s, chatmd.ConfigureDocumentMarkdownOptions)
	a.Bus.ResolvedDarkTarget = a.resolvedDarkTarget
	a.Bus.SetThemeSource = a.setThemeSource
	a.Bus.HasBlockingNavModal = bind2R(s, deskbridge.HasBlockingNavModal)
	a.Bus.ToggleSidebarClean = bind0(s, deskbridge.ToggleSidebarClean)
	a.Bus.OpenFilePreview = bind2(s, panelpreview.OpenFilePreview)
	a.Bus.OpenFilePreviewAtLine = bind3(s, panelpreview.OpenFilePreviewAtLine)
	a.Bus.FocusPreviewPanel = bind1(s, panelpreview.FocusPreviewPanel)
	a.Bus.PreviewRelPath = bind1R(s, panelpreview.PreviewRelPath)
	a.Bus.RefreshPreviewIfChanged = bind1(s, panelpreview.RefreshPreviewIfChanged)
	a.Bus.OpenFilesPanel = bind1(s, panelfiles.OpenFilesPanel)
	a.Bus.PreparePreviewFileTree = bind4(s, panelfiles.PreparePreviewFileTree)
	a.Bus.BuildPreviewFileTree = func(c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(string), p theme.Palette) {
		panelfiles.BuildPreviewFileTree(s, c, keyPrefix, st, openPath, onPick, p)
	}
	a.Bus.StartTerminal = bind1(s, panelterminal.StartTerminal)
	a.Bus.NewTerminalTab = bind0R(s, panelframe.NewTerminalTab)
	a.Bus.ForceClosePanelTab = bind2(s, panelframe.ForceClosePanelTab)
	a.Bus.ActiveSkinOverride = bind0R(s, panelskinstudio.ActiveSkinOverride)
	a.Bus.ActiveStudioSkin = bind0R2(s, panelskinstudio.ActiveStudioSkin)
	a.Bus.ApplySkinStudioID = bind1R(s, panelskinstudio.ApplySkinStudioID)
	a.Bus.OpenSkinStudioPanel = bind1(s, panelskinstudio.OpenSkinStudioPanel)
	a.Bus.HasSkinStudioDialog = bind0R(s, panelskinstudio.HasSkinStudioDialog)
	a.Bus.SkinStudioDisplayName = panelskinstudio.SkinStudioDisplayName
	a.Bus.BuildBackdropLayer = bind3(s, panelskinstudio.BuildBackdropLayer)
	a.Bus.OpenLightboxAnnotate = bind3(s, deskannotate.Open)
	a.Bus.SetWindowVibrancy = a.setWindowVibrancy
	a.Bus.SetFontSmoothingPreference = a.setFontSmoothingPreference
	a.Bus.SetGateway = a.setGateway
	a.Bus.ToggleModelStar = bind1(s, chatmodelmenu.ToggleModelStar)
	a.Bus.ChangeLocale = bind1(s, deskbridge.ChangeLocale)
	a.Bus.CurrentChosenLocale = bind0R(s, deskbridge.CurrentChosenLocale)
	a.Bus.IsOpenAtLogin = bind0R(s, deskupdater.IsOpenAtLogin)
	a.Bus.ToggleOpenAtLogin = bind1(s, deskupdater.ToggleOpenAtLogin)
	a.Bus.ToggleCmdK = bind1(s, deskoverlays.ToggleCmdK)
	a.Bus.OpenSession = a.openSession
	a.Bus.ReloadSessions = a.reloadSessions
	a.Bus.RestoreDraft = a.restoreDraft
	a.Bus.DisposeSessionView = a.disposeSessionView
	a.Bus.OpenSessionDeleteConfirm = bind1(s, sidebarsess.OpenSessionDeleteConfirm)
	a.Bus.SetSessionArchived = bind2(s, sidebarsess.SetSessionArchived)
	a.Bus.SetSessionActivity = bind2(s, sidebarsess.SetSessionActivity)
	a.Bus.PruneHistorySession = bind1(s, sidebarsess.PruneHistorySession)
	a.Bus.RemoveCollapsedThread = bindVar1(s, sidebarsess.RemoveCollapsedThread)
	a.Bus.RequestPermissionModeChange = bind1(s, chattools.RequestPermissionModeChange)
	a.Bus.SyncSessionModelAndEffortOnSwitch = bind0(s, chatmodelmenu.SyncSessionModelAndEffortOnSwitch)
	a.Bus.OnWorkspaceChanged = bind0(s, sidebarproj.OnWorkspaceChanged)
	a.Bus.OnSessionArchivedOrDeleted = func(sid string, deleted, wasArchived bool) {
		if deleted {
			turnhost.OnSessionDeletedUI(s, sid)
			s.AgentRuntime.OnSessionDeleted(sid)
		} else if !wasArchived {
			turnhost.OnSessionArchivedRuntime(s, sid)
			s.AgentRuntime.OnSessionArchived(sid)
		}
		deskwin.OnSessionArchivedOrDeleted(s, sid, deleted, wasArchived)
		shellbuiltin.PublishSessionArchiveOrDelete(s, sid, deleted, wasArchived)
	}
	a.Bus.RestoreSessionPanelState = bind1(s, deskwin.RestoreSessionPanelState)
	a.Bus.ExportAllSQLite = a.exportAllSQLite
	a.Bus.GarbageCollectMediaAsync = bind0(s, deskmedia.GarbageCollectMediaAsync)
	a.Bus.AppVersionString = bind0R(s, deskupdater.AppVersionString)
	a.Bus.UpdateProgressRatio = bind0R(s, deskupdater.UpdateProgressRatio)
	a.Bus.CheckForUpdates = bind1(s, deskupdater.CheckForUpdates)
	a.Bus.InstallPendingUpdate = bind0(s, deskupdater.InstallPendingUpdate)
	a.Bus.PausePendingUpdate = bind0(s, deskupdater.PausePendingUpdate)
	a.Bus.ResumePendingUpdate = bind0(s, deskupdater.ResumePendingUpdate)
	a.Bus.CancelPendingUpdate = bind0(s, deskupdater.CancelPendingUpdate)
	a.Bus.LocalizedUpdateNotes = deskupdater.SelectLocalizedNotes
	a.Bus.RelaunchForUpdate = bind0(s, deskupdater.RelaunchForUpdate)
	a.Bus.HandleFilesDropCopy = bind2R(s, panelfiles.HandleFilesDropCopy)
	a.Bus.HasMainGitDialog = bind0R(s, panelgit.HasMainGitDialog)
	a.Bus.HasSettingsChildOverlay = bind0R(s, setdialog.HasSettingsChildOverlay)
	a.Bus.AttachFilePaths = a.attachFilePaths
	a.Bus.AttachFilePathsFor = a.attachFilePathsFor
	a.Bus.CurrentContextUsage = bind0R2(s, chatcomposer.CurrentContextUsage)
	a.Bus.HasPendingApprovalForSession = bind1R(s, chattools.HasPendingApprovalForSession)
	a.Bus.NewChatInProject = bind1(s, sidebarproj.NewChatInProject)
	a.Bus.ProjectNameForSession = bind1R(s, sidebarsess.ProjectNameForSession)
	a.Bus.SetSessionPinned = bind2(s, sidebarsess.SetSessionPinned)
	a.Bus.BubbleMarkdownTheme = bind1R(s, chatmd.BubbleMarkdownTheme)
	a.Bus.ModelForSession = bind1R2(s, chatmodelmenu.ModelForSession)
	a.Bus.SaveCurrentDraft = a.saveCurrentDraft
	a.Bus.SessionTitleByID = a.sessionTitleByID
	a.Bus.ShowSession = a.showSession
	a.Bus.StartTurn = a.startTurn
	a.Bus.BuildSinglePanelTabContent = bind4(s, panelframe.BuildSinglePanelTabContent)
	a.Bus.CleanupPanelTab = bind1(s, panelframe.CleanupPanelTab)
	a.Bus.LoadFilePreview = bind1(s, panelpreview.LoadFilePreview)
	a.Bus.PanelTabNeedsCloseConfirm = bind1R(s, panelterminal.PanelTabNeedsCloseConfirm)
	a.Bus.RebindFilesPanel = bind4(s, panelfiles.RebindFilesPanel)
	a.Bus.RefreshGitPanel = bind1(s, panelgit.RefreshGitPanel)
	a.Bus.ResetPanelHeaderTransient = bind0(s, panelframe.ResetPanelHeaderTransient)
	a.Bus.ResolvedThemePalette = bind1R(s, panelskinstudio.ResolvedThemePalette)
	a.Bus.ChooseSkinStudioSystemTheme = bind1(s, panelskinstudio.ChooseSkinStudioSystemTheme)
	a.Bus.DeleteAllArchivedSessions = bind0(s, setstorage.DeleteAllArchivedSessions)
	a.Bus.OpenGitPanel = bind1(s, panelgit.OpenGitPanel)
	a.Bus.TogglePanelKindShortcut = bind2(s, panelframe.TogglePanelKindShortcut)
	a.Bus.PanelTabIcon = panelframe.PanelTabIcon
	a.Bus.PanelTabLabel = panelframe.PanelTabLabel
	a.Bus.PanelTabLabelFor = panelframe.PanelTabLabelFor
	a.Bus.PanelTabHasGitDialog = panelgit.PanelTabHasGitDialog
	a.Bus.BuildFilesConfirmDialogs = bind2(s, panelfiles.BuildFilesConfirmDialogs)
	a.Bus.BuildPanelAddMenu = bind2(s, panelframe.BuildPanelAddMenu)
	a.Bus.BuildSettingsModelsOverlays = bind2(s, setmodels.BuildSettingsModelsOverlays)
	a.Bus.BuildSettingsOverlay = bind2(s, setdialog.BuildSettingsOverlay)
	a.Bus.BuildSkinStudioDialogs = bind2(s, panelskinstudio.BuildSkinStudioDialogs)
	a.Bus.BuildStorageAndArchiveConfirmDialogs = bind2(s, setstorage.BuildStorageAndArchiveConfirmDialogs)
	a.Bus.BuildTerminalCloseConfirmDialog = bind2(s, panelterminal.BuildTerminalCloseConfirmDialog)
	a.Bus.BuildTerminalRenameDialog = bind2(s, panelterminal.BuildTerminalRenameDialog)
	a.Bus.BuildBranchMenuPopover = bind2(s, sidebarproj.BuildBranchMenuPopover)
	a.Bus.BuildComposerAutocompletePopover = bind2(s, chatcomposer.BuildComposerAutocompletePopover)
	a.Bus.BuildFileCandidatesPopover = bind2(s, chatfilelink.BuildFileCandidatesPopover)
	a.Bus.BuildFullAccessConfirmDialog = bind2(s, chattools.BuildFullAccessConfirmDialog)
	a.Bus.BuildModelMenu = bind2(s, chatmodelmenu.BuildModelMenu)
	a.Bus.BuildModelSwitchConfirmDialog = bind2(s, chatmodelmenu.BuildModelSwitchConfirmDialog)
	a.Bus.BuildPermissionMenu = bind2(s, chattools.BuildPermissionMenu)
	a.Bus.BuildProjectCreateDialog = bind2(s, sidebarproj.BuildProjectCreateDialog)
	a.Bus.BuildProjectFoldersDialog = bind2(s, sidebarproj.BuildProjectFoldersDialog)
	a.Bus.BuildProjectMenu = bind2(s, sidebarproj.BuildProjectMenu)
	a.Bus.BuildProjectPickerPopover = bind2(s, sidebarproj.BuildProjectPickerPopover)
	a.Bus.BuildProjectRemoveDialog = bind2(s, sidebarproj.BuildProjectRemoveDialog)
	a.Bus.BuildProjectSortMenu = bind2(s, sidebarsess.BuildProjectSortMenu)
	a.Bus.BuildSessionDeleteDialog = bind2(s, sidebarsess.BuildSessionDeleteDialog)
	a.Bus.BuildSessionMenu = bind2(s, sidebarsess.BuildSessionMenu)
	a.Bus.BuildSessionRenameDialog = bind2(s, sidebarsess.BuildSessionRenameDialog)
	a.Bus.BuildSidebarCarriedPill = bind2(s, sidebarproj.BuildSidebarCarriedPill)
	a.Bus.BuildSidebarDrawer = bind3(s, sidebarrail.BuildSidebarDrawer)
	a.Bus.BuildSidebarHoverCard = bind3(s, sidebarsess.BuildSidebarHoverCard)
	a.Bus.HasFocusedPopoutWindow = bind0R(s, deskwin.HasFocusedPopoutWindow)
	a.Bus.SaveCurrentSessionPanelState = bind0(s, deskwin.SaveCurrentSessionPanelState)
	a.Bus.CloseAllSessionTerminals = bind0(s, deskwin.CloseAllSessionTerminals)
	a.Bus.StartAutoUpdateLoop = bind1(s, deskupdater.StartAutoUpdateLoop)
	a.Bus.OpenAboutAndCheckUpdates = bind0(s, deskupdater.OpenAboutAndCheckUpdates)
	a.Bus.BuildThinkingMenu = bind2(s, chatrun.BuildThinkingMenu)
	a.Bus.AllDisplayProviders = bind0R(s, setproviders.AllDisplayProviders)
	a.Bus.OpenSessionWindow = bind1(s, deskwin.OpenSessionWindow)
	a.Bus.ExportSessionMarkdown = a.exportSessionMarkdown
	a.Bus.ExportSessionSQLite = a.exportSessionSQLite
	a.Bus.HasAnyOverlayOpen = a.hasAnyOverlayOpen
	a.Bus.SessionDescendants = bind1R(s, chatmodelmenu.SessionDescendants)
	a.Bus.MoveSessionToProject = bind2(s, sidebarproj.MoveSessionToProject)
	a.Bus.SetAllProjectsCollapsed = bind1(s, sidebarproj.SetAllProjectsCollapsed)
	a.Bus.SetGlobalProjectSortMode = bind1(s, sidebarproj.SetGlobalProjectSortMode)
	a.Bus.OpenFilesPanelFor = bind3(s, panelfiles.OpenFilesPanelFor)
	a.Bus.OpenGitPanelFor = bind2(s, panelgit.OpenGitPanelFor)
	a.Bus.SyncOpenPanelsWorkspace = func(force bool) {
		panelframe.SyncOpenPanelsWorkspace(s, force)
		turnhost.OnWorkspaceOrSessionChanged(s, s.CurrentID, s.CurrentSessionCWD())
	}
	a.Bus.InvalidateAutocompleteCaches = bind0(s, chatcomposer.InvalidateAutocompleteCaches)
	a.Bus.BuildSessionTreeNodes = func(p0 *ui.Context, p1 string, p2 string, p3 []state.SessionTreeNode, p4 []string, p5 bool, p6 time.Time, p7 theme.Palette) {
		sidebarrail.BuildSessionTreeNodes(&a.App, p0, p1, p2, p3, p4, p5, p6, p7)
	}
	a.Bus.EffectiveDarkTarget = bind1R(s, panelskinstudio.EffectiveDarkTarget)
	a.Bus.HasModalBackdropOpen = bind0R(s, deskbridge.HasModalBackdropOpen)
	a.Bus.HasUpdateIndicator = bind0R(s, deskupdater.HasUpdateIndicator)
	a.Bus.UnreadNotificationCount = bind0R(s, deskoverlays.UnreadNotificationCount)
	a.Bus.StepHistory = a.stepHistory
	a.Bus.BuildComposerWorkspaceBar = bind2(s, sidebarproj.BuildComposerWorkspaceBar)
	a.Bus.CurrentScope = bind0R(s, sidebarproj.CurrentScope)
	a.Bus.EffectivePermission = bind0R3(s, sidebarproj.EffectivePermission)
	a.Bus.RefreshProjectConfigFor = bind1(s, sidebarproj.RefreshProjectConfigFor)
	a.Bus.MediaThumbBitmapState = bind2R2(s, deskmedia.MediaThumbBitmapState)
	a.Bus.OpenMarkdownImageLightbox = bind4(s, deskmedia.OpenMarkdownImageLightbox)
	a.Bus.OpenSingleMarkdownImageLightbox = bind3(s, deskoverlays.OpenSingleMarkdownImageLightbox)
	a.Bus.PushDraftToSessionWindow = bind2(s, deskwin.PushDraftToSessionWindow)
	a.Bus.SyncSessionWindowDraft = bind1(s, deskwin.SyncSessionWindowDraftByID)
	a.Bus.RunCommandInTerminal = bind2(s, panelterminal.RunCommandInTerminal)
	a.Bus.SelectSettingsProvider = bind1(s, setproviders.SelectSettingsProvider)
	a.Bus.ReplaceSessionSummary = bind1(s, sidebarsess.ReplaceSessionSummary)
	a.Bus.AddAttachmentsFromDialog = a.addAttachmentsFromDialog
	a.Bus.AddAttachmentsFromDialogFor = a.addAttachmentsFromDialogFor
	a.Bus.TryPasteClipboardImage = a.tryPasteClipboardImage
	a.Bus.TryPasteClipboardImageFor = a.tryPasteClipboardImageFor
	a.Bus.CopyImageToClipboard = bind2R(s, deskmedia.CopyMediaImageToClipboard)
	a.Bus.OpenSentAttachment = bind3(s, chatcomposer.OpenSentAttachmentTarget)
	a.Bus.BuildSentAttachmentMenu = func(c *ui.Context, target kit.SentAttachment, onPreviewImage func(), menu *ui.Menu) {
		chatcomposer.BuildSentAttachmentContextMenu(s, c, target, onPreviewImage, menu)
	}
	a.Bus.RemoveQueueItem = a.removeQueueItem
	a.Bus.EditQueueItem = a.editQueueItem
	a.Bus.MoveQueueItem = a.moveQueueItem
	a.Bus.SendQueueItemNow = a.sendQueueItemNow
	a.Bus.PromoteQueueItemToSteer = a.promoteQueueItemToSteer
	a.Bus.StopCurrent = a.stopCurrent
	a.Bus.StopSession = a.stopSession
	a.Bus.ContextUsageForSession = bind1R2(s, chatcomposer.ContextUsageForSession)
	a.Bus.AddQuote = a.addQuote
	a.Bus.RemoveQuote = a.removeQuote
	a.Bus.BuildComposer = bind3(s, chatcomposer.BuildComposer)
	a.Bus.BuildComposerFor = bind3(s, chatcomposer.BuildComposerFor)
	a.Bus.BuildChatPaneFor = bind3(s, chattranscript.BuildChatPaneFor)
	a.Bus.BuildChatTitleControlFor = a.buildChatTitleControlForPane
	a.Bus.ObserveSelectionQuotePopoutInput = bind2(s, chattranscript.ObserveSelectionQuotePopoutInput)
	a.Bus.BuildThinkingBlock = func(p0 *ui.Context, p1 *state.SessionView, p2 *state.ChatMessage, p3 bool, p4 theme.Palette) {
		chattranscript.BuildThinkingBlock(&a.App, p0, p1, p2, p3, p4)
	}
	a.Bus.SubmitComposer = a.submitComposer
	a.Bus.SubmitPopoutComposer = bind4(s, deskwin.SubmitPopoutComposer)
	a.Bus.SendMessageToViewWithDelivery = a.sendMessageToViewWithDelivery
	a.Bus.OpenCommandsSettings = bind0(s, setdialog.OpenCommandsSettings)
	a.Bus.BuildCommandsSettingsOverlays = bind2(s, setdialog.BuildCommandsSettingsOverlays)
	a.Bus.HasSettingsCommandsOverlay = bind0R(s, setdialog.HasSettingsCommandsOverlay)
	a.Bus.BuildPersonalizationSettingsOverlays = bind2(s, setdialog.BuildPersonalizationSettingsOverlays)
	a.Bus.ExecuteCompactForSession = a.executeCompactForSession
	a.Bus.EffectiveProjectConfigFor = bind1R(s, sidebarproj.EffectiveProjectConfigFor)
	a.Bus.OnMainWindowFocused = a.onMainWindowFocused
	a.Bus.ClearComposerDraft = bind1(s, chatcomposer.ClearComposerDraft)
	a.Bus.ApplySessionProjectForClear = bind1(s, chatcomposer.ApplySessionProjectForClear)
	a.Bus.ExpandComposerForSessionAsync = func(sid, raw string, onDone func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
		return chatcomposer.ExpandComposerForSessionAsync(s, sid, raw, onDone)
	}
	a.Bus.BuildEnvironmentCard = bind4(s, deskoverlays.BuildEnvironmentCard)
	a.Bus.PopulateEnvironmentGitHost = bind2(s, panelgit.PopulateEnvironmentGitHost)
	a.Bus.BuildEnvCommitDialogOverlay = bind2(s, panelgit.BuildEnvCommitDialogOverlay)
	a.Bus.LoadBranchesFor = bind1(s, sidebarproj.LoadBranchesFor)
	a.Bus.SwitchGitBranch = bind2(s, sidebarproj.SwitchGitBranch)
	a.Bus.CreateAndSwitchGitBranch = bind2(s, sidebarproj.CreateAndSwitchGitBranch)
	a.Bus.CreateTurnModel = bind1R(s, setproviders.CreateTurnModel)
	a.Bus.ResolveComposerModelPricing = bind1R(s, sidebarsess.ResolveComposerModelPricing)
	a.Bus.OpenReviewPanel = func(c *ui.Context, sid, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
		panelpreview.OpenReviewPanel(s, c, sid, cwd, turnKey, title, singleFile, sum)
	}
	a.Bus.RequestDeliveryUndo = func(sid, cwd, turnKey, singlePath string, changeIDs []string) {
		turnhost.RequestDeliveryUndo(s, sid, cwd, turnKey, singlePath, changeIDs)
	}
	a.Bus.ExecuteDeliveryUndo = func(c *ui.Context) {
		turnhost.ExecuteDeliveryUndo(s, c)
	}
	a.Bus.ExecuteRevertWithFiles = func(c *ui.Context, undoFiles bool) {
		turnhost.ExecuteRevertWithFiles(s, c, undoFiles, a.startTurn)
	}
	a.Bus.OpenPlanPanel = func(c *ui.Context, sid, reqID, title, filePath, md string) {
		panelplan.OpenPlanPanel(s, c, sid, reqID, title, filePath, md)
	}
	a.Bus.DismissChoiceCard = bind2(s, turnhost.DismissChoiceCard)
	a.Bus.ResolveAskUser = bind2(s, turnhost.ResolveAskUser)
	a.Bus.ResolvePlanApproval = bind2(s, turnhost.ResolvePlanApproval)
	a.Bus.RetryTurnFromTodo = func(_ *ui.Context) { a.RetryConfirm = true }
	a.Bus.PanelFocusWithin = bind1R(s, panelframe.PanelFocusWithin)
	a.Bus.OpenTasksPanel = bind2(s, panelframe.OpenTasksPanel)
	a.Bus.OpenTracePanel = bind2(s, panelframe.OpenTracePanel)
	a.Bus.OpenScriptsSettings = bind1(s, setdialog.OpenScriptsSettings)
	a.Bus.BuildDiagnosticsOverlays = bind2(s, panelframe.BuildDiagnosticsOverlays)
	a.Bus.BuildScriptsSettingsOverlays = bind2(s, setdialog.BuildScriptsSettingsOverlays)
	a.Bus.BuildSetupStatusBar = bind2(s, setdialog.BuildSetupStatusBar)
	a.Bus.RunProjectScript = func(c *ui.Context, sid, projectID, cwd, scriptID string) {
		turnhost.RunProjectScript(s, c, sid, projectID, cwd, scriptID)
	}
	a.Bus.StopProjectScript = bind2(s, turnhost.StopProjectScript)
	a.Bus.RevealProjectScript = bind2(s, turnhost.RevealProjectScript)
	a.Bus.RunWorktreeInit = bind2R2(s, turnhost.RunWorktreeInitForSession)
	a.Bus.HasDiagnosticsModalOpen = bind0R(s, panelframe.HasDiagnosticsModalOpen)
	a.Bus.HasDiagnosticsPopoverOpen = bind0R(s, panelframe.HasDiagnosticsPopoverOpen)
	a.Bus.BuildExtensionsTopBar = bind2(s, turnhost.BuildExtensionsTopBar)
	a.Bus.BuildExtensionsHubPage = bind2(s, turnhost.BuildExtensionsHubPage)
	a.Bus.BuildExtensionsOverlays = bind2(s, turnhost.BuildExtensionsOverlays)
	a.Bus.BuildComposerExtWidgets = bind2(s, turnhost.BuildComposerExtWidgets)
	a.Bus.BuildSettingsExtOverlays = bind2(s, setdialog.BuildSettingsExtOverlays)
	a.Bus.OpenHookRunsModal = bind1(s, turnhost.OpenHookRunsModal)
	a.Bus.OpenMemoryFilePreview = bind2(s, turnhost.OpenMemoryFilePreview)
	a.Bus.HasExtensionsModalOpen = bind0R(s, turnhost.HasExtensionsModalOpen)
	a.Bus.RefreshPendingHooks = bind1(s, turnhost.RefreshPendingHooksForWorkspace)
	a.Bus.ClaimSteward = func(string) error { return errors.New("plugin runtime unavailable") }
	a.Bus.StopSteward = func() { a.AgentRuntime.Steward = state.StewardBannerState{} }
	a.Bus.ApplyCompactionProgress = chattranscript.ApplyCompactionProgressToView
	a.Bus.TriggerEndpointDiscovery = bind1(s, panelframe.TriggerEndpointDiscoveryForSession)
	a.Bus.OpenScriptEditor = bind2(s, setdialog.OpenScriptEditor)
	a.Bus.QuoteTerminalPaths = func(tab *state.PanelTab, paths []string) string {
		return panelterminal.QuotePathsForShellKind(paths, panelterminal.DetectTabShellKind(tab))
	}
	a.Bus.OpenUpdateDialog = bind0(s, deskupdater.OpenUpdateDialog)
	a.Bus.BuildUpdateDialog = func(c *ui.Context, p theme.Palette) { deskupdater.BuildUpdateDialog(s, c, p) }
	a.Bus.IsUpdateDialogOpen = bind0R(s, deskupdater.IsUpdateDialogOpen)
	a.Bus.OpenURL = func(rawURL, _ string, _ bool) error {
		if a.OpenExternalURL != nil {
			return a.OpenExternalURL(rawURL)
		}
		return mygo.Shell.OpenExternal(rawURL)
	}
	a.Bus.OpenMemoryDocumentPreview = func(c *ui.Context, sessionID, docID, name string, data []byte) error {
		return panelpreview.OpenMemoryDocumentPreview(s, c, sessionID, docID, name, data)
	}
	sessionops.WireBus(s, sessionops.BusDeps{
		StartTurn:              a.startTurn,
		TruncateAndRun:         a.truncateAndRunTurn,
		OpenSession:            a.openSession,
		EffectivePermissionFor: a.effectivePermissionFor,
		RequestEditResend:      turnhost.RequestEditResendWithFilesFor,
		RequestRevertWithFilesFor: func(c *ui.Context, sid string, msg *state.ChatMessage, last bool, fb func(*ui.Context, string, *state.ChatMessage, bool)) {
			turnhost.RequestRevertWithFilesFor(s, c, sid, msg, last, fb)
		},
		TogglePlanModeFor:        bind2(s, turnhost.TogglePlanModeFor),
		SendChoiceCardMessageFor: bind4(s, turnhost.SendChoiceCardMessageFor),
	})
	a.Bus.SendNativeUIMessage = func(c *ui.Context, sid, key, disp, model string) {
		turnhost.SendNativeUIMessage(s, c, sid, key, disp, model)
	}
	a.Bus.SaveNativeUIState = bind3(s, turnhost.SaveNativeUIState)
	shellbuiltin.WirePluginBus(s)
}
