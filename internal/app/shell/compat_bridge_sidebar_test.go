// compat_bridge_sidebar_test.go 供 shell 整合回归测试直接访问 sidebar 垂直原子域入口（仅测试编译，不进入生产包）。
package shell

import (
	"github.com/egoist/mygo/ui"
	subsidebarprojects "plume/internal/app/sidebar/projects"
	subsidebarrail "plume/internal/app/sidebar/rail"
	subsidebarsessions "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/tokens/theme"
	"time"
)

func (a *app) addFolderToProject(projectID, dir string) {
	a.ensureBus()
	subsidebarprojects.AddFolderToProject(&a.App, projectID, dir)
}
func (a *app) addProjectFromDialog() { a.ensureBus(); subsidebarprojects.AddProjectFromDialog(&a.App) }
func (a *app) addProjectPath(dir string) *project.Project {
	a.ensureBus()
	return subsidebarprojects.AddProjectPath(&a.App, dir)
}
func (a *app) archiveProjectSessions(projectID string) {
	a.ensureBus()
	subsidebarprojects.ArchiveProjectSessions(&a.App, projectID)
}
func (a *app) buildBranchMenuPopover(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildBranchMenuPopover(&a.App, c, p)
}
func (a *app) buildComposerWorkspaceBar(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildComposerWorkspaceBar(&a.App, c, p)
}
func (a *app) buildProjectCreateDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildProjectCreateDialog(&a.App, c, p)
}
func (a *app) buildProjectFoldersDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildProjectFoldersDialog(&a.App, c, p)
}
func (a *app) buildProjectMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildProjectMenu(&a.App, c, p)
}
func (a *app) buildProjectPickerPopover(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildProjectPickerPopover(&a.App, c, p)
}
func (a *app) buildProjectRemoveDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildProjectRemoveDialog(&a.App, c, p)
}
func (a *app) buildSidebarCarriedPill(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildSidebarCarriedPill(&a.App, c, p)
}
func (a *app) buildSidebarProjectGroup(c *ui.Context, keyPrefix string, projIdx int, proj project.Project, sessions []session.Summary, nodes []state.SessionTreeNode, rootIDs []string, now time.Time, p theme.Palette) {
	a.ensureBus()
	subsidebarprojects.BuildSidebarProjectGroup(&a.App, c, keyPrefix, projIdx, proj, sessions, nodes, rootIDs, now, p)
}
func (a *app) closeProjectWriter() { a.ensureBus(); subsidebarprojects.CloseProjectWriter(&a.App) }
func (a *app) createProject(name string, folders []string) *project.Project {
	a.ensureBus()
	return subsidebarprojects.CreateProject(&a.App, name, folders)
}
func (a *app) currentScope() workspace.Scope {
	a.ensureBus()
	return subsidebarprojects.CurrentScope(&a.App)
}
func (a *app) effectivePermission() (mode agent.PermissionMode, tightened bool, warnings []string) {
	a.ensureBus()
	return subsidebarprojects.EffectivePermission(&a.App)
}
func (a *app) moveProject(from, to int) {
	a.ensureBus()
	subsidebarprojects.MoveProject(&a.App, from, to)
}
func (a *app) moveSessionToProject(sessionID, projectID string) {
	a.ensureBus()
	subsidebarprojects.MoveSessionToProject(&a.App, sessionID, projectID)
}
func (a *app) newChatInProject(projectID string) {
	a.ensureBus()
	subsidebarprojects.NewChatInProject(&a.App, projectID)
}
func (a *app) onWorkspaceChanged() { a.ensureBus(); subsidebarprojects.OnWorkspaceChanged(&a.App) }
func (a *app) openProjectCreateDialog() {
	a.ensureBus()
	subsidebarprojects.OpenProjectCreateDialog(&a.App)
}
func (a *app) refreshGitStatusFor(cwd string, force bool) {
	a.ensureBus()
	subsidebarprojects.RefreshGitStatusFor(&a.App, cwd, force)
}
func (a *app) refreshProjectConfigFor(cwd string) {
	a.ensureBus()
	subsidebarprojects.RefreshProjectConfigFor(&a.App, cwd)
}
func (a *app) removeProject(projectID string) {
	a.ensureBus()
	subsidebarprojects.RemoveProject(&a.App, projectID)
}
func (a *app) renameProject(projectID, newName string) {
	a.ensureBus()
	subsidebarprojects.RenameProject(&a.App, projectID, newName)
}
func (a *app) reorderProjectSession(projectID string, currentRootIDs []string, from, to int) {
	a.ensureBus()
	subsidebarprojects.ReorderProjectSession(&a.App, projectID, currentRootIDs, from, to)
}
func (a *app) saveProjects() { a.ensureBus(); subsidebarprojects.SaveProjects(&a.App) }
func (a *app) scopeForSession(sessionID string) workspace.Scope {
	a.ensureBus()
	return subsidebarprojects.ScopeForSession(&a.App, sessionID)
}
func (a *app) selectWorkspaceProject(projectID string) {
	a.ensureBus()
	subsidebarprojects.SelectWorkspaceProject(&a.App, projectID)
}
func (a *app) setAllProjectsCollapsed(collapsed bool) {
	a.ensureBus()
	subsidebarprojects.SetAllProjectsCollapsed(&a.App, collapsed)
}
func (a *app) setGlobalProjectSortMode(mode string) {
	a.ensureBus()
	subsidebarprojects.SetGlobalProjectSortMode(&a.App, mode)
}
func (a *app) writeProjectsInOrder() { a.ensureBus(); subsidebarprojects.WriteProjectsInOrder(&a.App) }

var formatGroupedInt = subsidebarprojects.FormatGroupedInt

func (a *app) buildRail(c *ui.Context, p theme.Palette, topSpacerH float32) {
	a.ensureBus()
	subsidebarrail.BuildRail(&a.App, c, p, topSpacerH)
}
func (a *app) buildSessionTreeNodes(c *ui.Context, keyPrefix string, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	a.ensureBus()
	subsidebarrail.BuildSessionTreeNodes(&a.App, c, keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
}
func (a *app) buildSidebar(c *ui.Context, p theme.Palette, innerSidebarW, openProgress float32) {
	a.ensureBus()
	subsidebarrail.BuildSidebar(&a.App, c, p, innerSidebarW, openProgress)
}
func (a *app) buildSidebarDrawer(c *ui.Context, p theme.Palette, topInset float32) {
	a.ensureBus()
	subsidebarrail.BuildSidebarDrawer(&a.App, c, p, topInset)
}
func (a *app) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	a.ensureBus()
	return subsidebarrail.BuildSidebarResizer(&a.App, c, winW, sidebarW, maxSidebarW, openProgress, topInset)
}
func (a *app) buildSidebarTopRow(c *ui.Context, p theme.Palette, topBarH, sidebarW, openProgress, toolbarEndX float32, showDivider bool) {
	a.ensureBus()
	subsidebarrail.BuildSidebarTopRow(&a.App, c, p, topBarH, sidebarW, openProgress, toolbarEndX, showDivider)
}
func (a *app) buildTopToolbar(c *ui.Context, p theme.Palette, left, topBarH float32) {
	a.ensureBus()
	subsidebarrail.BuildTopToolbar(&a.App, c, p, left, topBarH)
}
func (a *app) buildTopToolbarControls(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarrail.BuildTopToolbarControls(&a.App, c, p)
}
func (a *app) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	a.ensureBus()
	return subsidebarrail.SidebarWidthFor(&a.App, windowWidth)
}

const topToolbarWidth = subsidebarrail.TopToolbarWidth

func (a *app) beginSidebarHoverCardFrame() {
	a.ensureBus()
	subsidebarsessions.BeginSidebarHoverCardFrame(&a.App)
}
func (a *app) buildGroupActivity(c *ui.Context, sessions []session.Summary, count int, countColor ui.Color, p theme.Palette) {
	a.ensureBus()
	subsidebarsessions.BuildGroupActivity(&a.App, c, sessions, count, countColor, p)
}
func (a *app) buildProjectSortMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarsessions.BuildProjectSortMenu(&a.App, c, p)
}
func (a *app) buildSessionDeleteDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarsessions.BuildSessionDeleteDialog(&a.App, c, p)
}
func (a *app) buildSessionMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarsessions.BuildSessionMenu(&a.App, c, p)
}
func (a *app) buildSessionRenameDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsidebarsessions.BuildSessionRenameDialog(&a.App, c, p)
}
func (a *app) buildSidebarHoverCard(c *ui.Context, p theme.Palette, topInset float32) {
	a.ensureBus()
	subsidebarsessions.BuildSidebarHoverCard(&a.App, c, p, topInset)
}
func (a *app) buildThreadFoldButton(c *ui.Context, key, sessionID, title string, collapsed, reduced bool, p theme.Palette, onRightClick func(ui.Element)) (focusVisible, pressed bool) {
	a.ensureBus()
	return subsidebarsessions.BuildThreadFoldButton(&a.App, c, key, sessionID, title, collapsed, reduced, p, onRightClick)
}
func (a *app) buildThreadFoldedBadge(c *ui.Context, children []session.Summary, p theme.Palette, reduced bool) {
	a.ensureBus()
	subsidebarsessions.BuildThreadFoldedBadge(&a.App, c, children, p, reduced)
}
func (a *app) canStepHistory(delta int) bool {
	a.ensureBus()
	return subsidebarsessions.CanStepHistory(&a.App, delta)
}
func (a *app) deleteSession(id string) { a.ensureBus(); subsidebarsessions.DeleteSession(&a.App, id) }
func (a *app) ensureSessionCardStats(summary session.Summary) (session.Stats, session.SpendSummary, bool, bool) {
	a.ensureBus()
	return subsidebarsessions.EnsureSessionCardStats(&a.App, summary)
}
func (a *app) expandParentForSession(sessionID string) {
	a.ensureBus()
	subsidebarsessions.ExpandParentForSession(&a.App, sessionID)
}
func (a *app) groupActivityOf(sessions []session.Summary) (mark subsidebarsessions.GroupActivityMark, activeCount int) {
	a.ensureBus()
	return subsidebarsessions.GroupActivityOf(&a.App, sessions)
}
func (a *app) groupedSidebarSessions() (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	a.ensureBus()
	return subsidebarsessions.GroupedSidebarSessions(&a.App)
}
func (a *app) historyStepTarget(delta int) (idx int, ok bool) {
	a.ensureBus()
	return subsidebarsessions.HistoryStepTarget(&a.App, delta)
}
func (a *app) isParentSessionCollapsed(parentID string) bool {
	a.ensureBus()
	return subsidebarsessions.IsParentSessionCollapsed(&a.App, parentID)
}
func (a *app) isSectionCollapsed(key string) bool {
	a.ensureBus()
	return subsidebarsessions.IsSectionCollapsed(&a.App, key)
}
func (a *app) isSidebarDragging() bool {
	a.ensureBus()
	return subsidebarsessions.IsSidebarDragging(&a.App)
}
func (a *app) markSessionViewed(id string) {
	a.ensureBus()
	subsidebarsessions.MarkSessionViewed(&a.App, id)
}
func (a *app) openSessionDeleteConfirm(s session.Summary) {
	a.ensureBus()
	subsidebarsessions.OpenSessionDeleteConfirm(&a.App, s)
}
func (a *app) openSessionMenuAtAnchor(sessionID, anchorKey string) {
	a.ensureBus()
	subsidebarsessions.OpenSessionMenuAtAnchor(&a.App, sessionID, anchorKey)
}
func (a *app) openSessionMenuAtPoint(sessionID string, pt ui.Point) {
	a.ensureBus()
	subsidebarsessions.OpenSessionMenuAtPoint(&a.App, sessionID, pt)
}
func (a *app) openSessionMenuAtPointForRow(sessionID, anchorKey string, pt ui.Point) {
	a.ensureBus()
	subsidebarsessions.OpenSessionMenuAtPointForRow(&a.App, sessionID, anchorKey, pt)
}
func (a *app) openSessionMenuBelowAnchor(sessionID string) {
	a.ensureBus()
	subsidebarsessions.OpenSessionMenuBelowAnchor(&a.App, sessionID)
}
func (a *app) projectNameForSession(s session.Summary) string {
	a.ensureBus()
	return subsidebarsessions.ProjectNameForSession(&a.App, s)
}
func (a *app) pruneHistorySession(deletedID string) {
	a.ensureBus()
	subsidebarsessions.PruneHistorySession(&a.App, deletedID)
}
func (a *app) removeCollapsedThread(ids ...string) {
	a.ensureBus()
	subsidebarsessions.RemoveCollapsedThread(&a.App, ids...)
}
func (a *app) replaceSessionSummary(updated session.Summary) {
	a.ensureBus()
	subsidebarsessions.ReplaceSessionSummary(&a.App, updated)
}
func (a *app) resolveComposerModelPricing(model state.ComposerModel) *llm.ModelPricing {
	a.ensureBus()
	return subsidebarsessions.ResolveComposerModelPricing(&a.App, model)
}
func (a *app) sessionIsActivelyRunningOrWaiting(id string) bool {
	a.ensureBus()
	return subsidebarsessions.SessionIsActivelyRunningOrWaiting(&a.App, id)
}
func (a *app) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, arg0 float32, p theme.Palette, onClick func()) {
	a.ensureBus()
	subsidebarsessions.SessionMenuItem(&a.App, c, key, icon, label, danger, arg0, p, onClick)
}
func (a *app) setSessionActivity(id string, mark state.SessionActivity) {
	a.ensureBus()
	subsidebarsessions.SetSessionActivity(&a.App, id, mark)
}
func (a *app) setSessionArchived(id string, archived bool) {
	a.ensureBus()
	subsidebarsessions.SetSessionArchived(&a.App, id, archived)
}
func (a *app) setSessionPinned(id string, pinned bool) {
	a.ensureBus()
	subsidebarsessions.SetSessionPinned(&a.App, id, pinned)
}
func (a *app) setSessionUnreadWithToast(id string, unread, notifySuccess bool) {
	a.ensureBus()
	subsidebarsessions.SetSessionUnreadWithToast(&a.App, id, unread, notifySuccess)
}
func (a *app) shouldShowSessionInSidebar(s session.Summary) bool {
	a.ensureBus()
	return subsidebarsessions.ShouldShowSessionInSidebar(&a.App, s)
}
func (a *app) sidebarGroups() *state.SidebarGroupsCache {
	a.ensureBus()
	return subsidebarsessions.SidebarGroups(&a.App)
}
func (a *app) toggleParentSessionCollapsed(parentID string) {
	a.ensureBus()
	subsidebarsessions.ToggleParentSessionCollapsed(&a.App, parentID)
}
func (a *app) toggleSectionCollapsed(key string) {
	a.ensureBus()
	subsidebarsessions.ToggleSectionCollapsed(&a.App, key)
}
func (a *app) trackSidebarHoverCard(c *ui.Context, kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	a.ensureBus()
	subsidebarsessions.TrackSidebarHoverCard(&a.App, c, kind, id, rect)
}

var buildSessionTree = subsidebarsessions.BuildSessionTree
var drawThreadBranchConnector = subsidebarsessions.DrawThreadBranchConnector
var formatCardCacheRate = subsidebarsessions.FormatCardCacheRate
var formatCardTokens = subsidebarsessions.FormatCardTokens
var formatSessionCost = subsidebarsessions.FormatSessionCost
var formatSessionSpendOrEstimate = subsidebarsessions.FormatSessionSpendOrEstimate

const groupMarkApproval = subsidebarsessions.GroupMarkApproval
const hoverCardGap = subsidebarsessions.HoverCardGap
const hoverCardLeaveDuration = subsidebarsessions.HoverCardLeaveDuration

var newSessionListState = subsidebarsessions.NewSessionListState

const sessionDeleteDialogW = subsidebarsessions.SessionDeleteDialogW

var sessionExactTime = subsidebarsessions.SessionExactTime

const sessionMenuWidth = subsidebarsessions.SessionMenuWidth
const sessionRenameDialogW = subsidebarsessions.SessionRenameDialogW
const sessionTimeRefreshStep = subsidebarsessions.SessionTimeRefreshStep
