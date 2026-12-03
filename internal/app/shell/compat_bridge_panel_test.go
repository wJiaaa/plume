// compat_bridge_panel_test.go 供 shell 整合回归测试直接访问 panel 垂直原子域入口（仅测试编译，不进入生产包）。
package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/frame"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/preview"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/core/skinstudio"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildFilesConfirmDialogs(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	files.BuildFilesConfirmDialogs(&a.App, c, p)
}
func (a *app) buildFilesPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	a.ensureBus()
	files.BuildFilesPane(&a.App, c, tab, p)
}
func (a *app) closePreviewTabsUnder(c *ui.Context, removed []string) {
	a.ensureBus()
	files.ClosePreviewTabsUnder(&a.App, c, removed)
}
func (a *app) commitFilesRename(c *ui.Context, st *state.FilesPanelState) {
	a.ensureBus()
	files.CommitFilesRename(&a.App, c, st)
}
func (a *app) confirmPermanentDeleteFiles(c *ui.Context) {
	a.ensureBus()
	files.ConfirmPermanentDeleteFiles(&a.App, c)
}
func (a *app) createNewFileInFilesPanel(c *ui.Context, st *state.FilesPanelState) {
	a.ensureBus()
	files.CreateNewFileInFilesPanel(&a.App, c, st)
}
func (a *app) duplicateFilePaths(c *ui.Context, st *state.FilesPanelState, paths []string) {
	a.ensureBus()
	files.DuplicateFilePaths(&a.App, c, st, paths)
}
func (a *app) finalizeFileTreeDrag(c *ui.Context, st *state.FilesPanelState, rows []files.FlatFileRow, frameRects map[string]ui.Rect, sample files.FileTreeDragSample) {
	a.ensureBus()
	files.FinalizeFileTreeDrag(&a.App, c, st, rows, frameRects, sample)
}
func (a *app) handleFilesDropCopy(st *state.FilesPanelState, paths []string) bool {
	a.ensureBus()
	return files.HandleFilesDropCopy(&a.App, st, paths)
}
func (a *app) moveOrCopyFilePaths(c *ui.Context, st *state.FilesPanelState, srcs []string, dstDir string, cut, overwrite bool) bool {
	a.ensureBus()
	return files.MoveOrCopyFilePaths(&a.App, c, st, srcs, dstDir, cut, overwrite)
}
func (a *app) openFilesPanel(c *ui.Context) { a.ensureBus(); files.OpenFilesPanel(&a.App, c) }
func (a *app) openFilesPanelFor(c *ui.Context, cwd string, extra []string) {
	a.ensureBus()
	files.OpenFilesPanelFor(&a.App, c, cwd, extra)
}
func (a *app) rebindFilesPanel(st *state.FilesPanelState, cwd string, extra []string, force bool) {
	a.ensureBus()
	files.RebindFilesPanel(&a.App, st, cwd, extra, force)
}
func (a *app) requestPermanentDeleteFiles(st *state.FilesPanelState, paths []string) {
	a.ensureBus()
	files.RequestPermanentDeleteFiles(&a.App, st, paths)
}
func (a *app) runFilesSearch(st *state.FilesPanelState) {
	a.ensureBus()
	files.RunFilesSearch(&a.App, st)
}
func (a *app) startFilesRename(c *ui.Context, st *state.FilesPanelState, target string) {
	a.ensureBus()
	files.StartFilesRename(&a.App, c, st, target)
}

type fileTreeDragSample = files.FileTreeDragSample

const flatFileNode = files.FlatFileNode

type flatFileRow = files.FlatFileRow

var resetFilesDragState = files.ResetFilesDragState

func (a *app) addTerminalTab(c *ui.Context) { a.ensureBus(); frame.AddTerminalTab(&a.App, c) }
func (a *app) buildPanel(c *ui.Context, p theme.Palette, innerPanelW, panelProgress float32, inCardHeader, maximized, compact bool, toggleRightPad float32) {
	a.ensureBus()
	frame.BuildPanel(&a.App, c, p, innerPanelW, panelProgress, inCardHeader, maximized, compact, toggleRightPad)
}
func (a *app) buildPanelAddMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	frame.BuildPanelAddMenu(&a.App, c, p)
}
func (a *app) buildPanelResizer(c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	a.ensureBus()
	return frame.BuildPanelResizer(&a.App, c, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset)
}
func (a *app) buildPanelToggle(c *ui.Context, p theme.Palette, top, right float32) {
	a.ensureBus()
	frame.BuildPanelToggle(&a.App, c, p, top, right)
}
func (a *app) buildPanelTopRow(c *ui.Context, p theme.Palette, panelW, panelProgress, leftPad, rightPad float32, maximized, compact bool) {
	a.ensureBus()
	frame.BuildPanelTopRow(&a.App, c, p, panelW, panelProgress, leftPad, rightPad, maximized, compact)
}
func (a *app) buildSinglePanelTabContent(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenTermW float32) {
	a.ensureBus()
	frame.BuildSinglePanelTabContent(&a.App, c, tab, p, frozenTermW)
}
func (a *app) cleanupPanelTab(tab *state.PanelTab) { a.ensureBus(); frame.CleanupPanelTab(&a.App, tab) }
func (a *app) closeAllTerminals()                  { a.ensureBus(); frame.CloseAllTerminals(&a.App) }
func (a *app) closePanelTab(c *ui.Context, id int) { a.ensureBus(); frame.ClosePanelTab(&a.App, c, id) }
func (a *app) finishPanelDrag()                    { a.ensureBus(); frame.FinishPanelDrag(&a.App) }
func (a *app) flushPendingPanelHeaderActions(c *ui.Context) {
	a.ensureBus()
	frame.FlushPendingPanelHeaderActions(&a.App, c)
}
func (a *app) forceClosePanelTab(c *ui.Context, id int) {
	a.ensureBus()
	frame.ForceClosePanelTab(&a.App, c, id)
}
func (a *app) handlePanelTabScrollInput(ev ui.InputEvent, reduced bool) bool {
	a.ensureBus()
	return frame.HandlePanelTabScrollInput(&a.App, ev, reduced)
}
func (a *app) newTerminalTab() *state.PanelTab { a.ensureBus(); return frame.NewTerminalTab(&a.App) }
func (a *app) openPanel(c *ui.Context)         { a.ensureBus(); frame.OpenPanel(&a.App, c) }
func (a *app) panelConsumesEscape(c *ui.Context) bool {
	a.ensureBus()
	return frame.PanelConsumesEscape(&a.App, c)
}
func (a *app) panelFocusWithin(c *ui.Context) bool {
	a.ensureBus()
	return frame.PanelFocusWithin(&a.App, c)
}
func (a *app) panelWidthFor(windowWidth, sidebarWidth float32) (width, minWidth, maxWidth float32) {
	a.ensureBus()
	return frame.PanelWidthFor(&a.App, windowWidth, sidebarWidth)
}
func (a *app) resetPanelHeaderTransient() { a.ensureBus(); frame.ResetPanelHeaderTransient(&a.App) }
func (a *app) selectPanelTab(c *ui.Context, id int) {
	a.ensureBus()
	frame.SelectPanelTab(&a.App, c, id)
}
func (a *app) setPanelMaximized(c *ui.Context, maximized bool) {
	a.ensureBus()
	frame.SetPanelMaximized(&a.App, c, maximized)
}
func (a *app) syncOpenPanelsWorkspace(force bool) {
	a.ensureBus()
	frame.SyncOpenPanelsWorkspace(&a.App, force)
}
func (a *app) togglePanel(c *ui.Context) { a.ensureBus(); frame.TogglePanel(&a.App, c) }
func (a *app) togglePanelKindShortcut(c *ui.Context, kind state.PanelTabKind) {
	a.ensureBus()
	frame.TogglePanelKindShortcut(&a.App, c, kind)
}

var panelTabIcon = frame.PanelTabIcon
var panelTabLabel = frame.PanelTabLabel
var panelTabLabelFor = frame.PanelTabLabelFor

func (a *app) buildGitPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	a.ensureBus()
	git.BuildGitPane(&a.App, c, tab, p)
}
func (a *app) gitSmallPillButton(c *ui.Context, key, label string, p theme.Palette, disabled bool, onClick func()) {
	a.ensureBus()
	git.GitSmallPillButton(&a.App, c, key, label, p, disabled, onClick)
}
func (a *app) hasMainGitDialog() bool     { a.ensureBus(); return git.HasMainGitDialog(&a.App) }
func (a *app) openGitPanel(c *ui.Context) { a.ensureBus(); git.OpenGitPanel(&a.App, c) }
func (a *app) openGitPanelFor(c *ui.Context, cwd string) {
	a.ensureBus()
	git.OpenGitPanelFor(&a.App, c, cwd)
}
func (a *app) openEnvCommitDialog(cwd string) {
	a.ensureBus()
	git.OpenEnvCommitDialog(&a.App, cwd)
}
func (a *app) populateEnvironmentGitHost(host *envview.Host, cwd string) {
	a.ensureBus()
	git.PopulateEnvironmentGitHost(&a.App, host, cwd)
}
func (a *app) runEnvGitQuickAction(cwd string, action envview.GitActionKind) {
	a.ensureBus()
	git.RunEnvGitQuickAction(&a.App, cwd, action)
}
func (a *app) syncAfterEnvOrPanelGitMutation(cwd string) {
	a.ensureBus()
	git.SyncAfterEnvOrPanelGitMutation(&a.App, cwd)
}
func (a *app) refreshGitPanel(st *state.GitPanelState) {
	a.ensureBus()
	git.RefreshGitPanel(&a.App, st)
}
func (a *app) toggleGitChangeFile(st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	a.ensureBus()
	git.ToggleGitChangeFile(&a.App, st, ch, staged)
}

var computeGitSyncPlan = git.ComputeGitSyncPlan
var gitChangeDiffKey = git.GitChangeDiffKey

const gitGraphLaneWidth = git.GitGraphLaneWidth

var panelTabHasGitDialog = git.PanelTabHasGitDialog

func (a *app) buildPreviewPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	a.ensureBus()
	preview.BuildPreviewPane(&a.App, c, tab, p)
}
func (a *app) focusPreviewPanel(c *ui.Context) { a.ensureBus(); preview.FocusPreviewPanel(&a.App, c) }
func (a *app) loadFilePreview(st *state.PreviewPanelState) {
	a.ensureBus()
	preview.LoadFilePreview(&a.App, st)
}
func (a *app) openFilePreview(c *ui.Context, filePath string) {
	a.ensureBus()
	preview.OpenFilePreview(&a.App, c, filePath)
}
func (a *app) openFilePreviewAtLine(c *ui.Context, filePath string, line int) {
	a.ensureBus()
	preview.OpenFilePreviewAtLine(&a.App, c, filePath, line)
}
func (a *app) previewRelPath(clean string) string {
	a.ensureBus()
	return preview.PreviewRelPath(&a.App, clean)
}

var isImageDimensionsSafe = preview.IsImageDimensionsSafe

func (a *app) activeSkinOverride() *theme.SkinOverride {
	a.ensureBus()
	return panelskinstudio.ActiveSkinOverride(&a.App)
}
func (a *app) activeStudioSkin() (skinstudio.StudioSkin, bool) {
	a.ensureBus()
	return panelskinstudio.ActiveStudioSkin(&a.App)
}
func (a *app) applySkinStudioID(id *string) bool {
	a.ensureBus()
	return panelskinstudio.ApplySkinStudioID(&a.App, id)
}
func (a *app) buildSkinStudioDialogs(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	panelskinstudio.BuildSkinStudioDialogs(&a.App, c, p)
}
func (a *app) buildSkinStudioPane(c *ui.Context, arg0 *state.PanelTab, p theme.Palette) {
	a.ensureBus()
	panelskinstudio.BuildSkinStudioPane(&a.App, c, arg0, p)
}
func (a *app) chooseSkinStudioSystemTheme(source mygo.ThemeSource) {
	a.ensureBus()
	panelskinstudio.ChooseSkinStudioSystemTheme(&a.App, source)
}
func (a *app) effectiveDarkTarget(c *ui.Context) bool {
	a.ensureBus()
	return panelskinstudio.EffectiveDarkTarget(&a.App, c)
}
func (a *app) hasSkinStudioDialog() bool {
	a.ensureBus()
	return panelskinstudio.HasSkinStudioDialog(&a.App)
}
func (a *app) initSkinStudio() { a.ensureBus(); panelskinstudio.InitSkinStudio(&a.App) }
func (a *app) openSkinStudioPanel(c *ui.Context) {
	a.ensureBus()
	panelskinstudio.OpenSkinStudioPanel(&a.App, c)
}
func (a *app) resolvedThemePalette(c *ui.Context) theme.Palette {
	a.ensureBus()
	return panelskinstudio.ResolvedThemePalette(&a.App, c)
}

var skinStudioDisplayName = panelskinstudio.SkinStudioDisplayName
var skinStudioGridCols = panelskinstudio.SkinStudioGridCols

func (a *app) buildTerminalCloseConfirmDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	panelterminal.BuildTerminalCloseConfirmDialog(&a.App, c, p)
}
func (a *app) buildTerminalPane(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenW float32) {
	a.ensureBus()
	panelterminal.BuildTerminalPane(&a.App, c, tab, p, frozenW)
}
func (a *app) buildTerminalRenameDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	panelterminal.BuildTerminalRenameDialog(&a.App, c, p)
}
func (a *app) commitTerminalRename() { a.ensureBus(); panelterminal.CommitTerminalRename(&a.App) }
func (a *app) handleTerminalOpenLink(tab *state.PanelTab, raw string) bool {
	a.ensureBus()
	return panelterminal.HandleTerminalOpenLink(&a.App, tab, raw)
}
func (a *app) openTerminalRenameDialog(c *ui.Context, tab *state.PanelTab) {
	a.ensureBus()
	panelterminal.OpenTerminalRenameDialog(&a.App, c, tab)
}
func (a *app) openTerminalSearch(c *ui.Context, tab *state.PanelTab) {
	a.ensureBus()
	panelterminal.OpenTerminalSearch(&a.App, c, tab)
}
func (a *app) panelTabNeedsCloseConfirm(tab *state.PanelTab) bool {
	a.ensureBus()
	return panelterminal.PanelTabNeedsCloseConfirm(&a.App, tab)
}
func (a *app) resolveTerminalFileLink(tab *state.PanelTab, raw string) (string, int, bool) {
	a.ensureBus()
	return panelterminal.ResolveTerminalFileLink(&a.App, tab, raw)
}
func (a *app) restartTerminalTab(c *ui.Context, tab *state.PanelTab) {
	a.ensureBus()
	panelterminal.RestartTerminalTab(&a.App, c, tab)
}
func (a *app) runCommandInTerminal(c *ui.Context, raw string) {
	a.ensureBus()
	panelterminal.RunCommandInTerminal(&a.App, c, raw)
}
func (a *app) startTerminal(tab *state.PanelTab) {
	a.ensureBus()
	panelterminal.StartTerminal(&a.App, tab)
}
func (a *app) stopTerminal(tab *state.PanelTab) {
	a.ensureBus()
	panelterminal.StopTerminal(&a.App, tab)
}

var cleanShellCommand = panelterminal.CleanShellCommand
var extractTerminalProcessName = panelterminal.ExtractTerminalProcessName
var mixTerminalTheme = panelterminal.MixTerminalTheme
var splitPathAndLine = panelterminal.SplitPathAndLine
var terminalTabDisplayLabel = panelterminal.TerminalTabDisplayLabel
