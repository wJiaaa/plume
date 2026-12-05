// entry.go 定义 projects 原子业务包的控制器视图壳与对外公开入口。
package projects

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
	"time"
)

type view struct {
	*state.App
}

func AddFolderToProject(a *state.App, projectID, dir string) {
	(&view{App: a}).addFolderToProject(projectID, dir)
}

func AddProjectFromDialog(a *state.App) {
	(&view{App: a}).addProjectFromDialog()
}

func AddProjectPath(a *state.App, dir string) *project.Project {
	return (&view{App: a}).addProjectPath(dir)
}

func ArchiveProjectSessions(a *state.App, projectID string) {
	(&view{App: a}).archiveProjectSessions(projectID)
}

func BuildBranchMenuPopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildBranchMenuPopover(c, p)
}

func BuildComposerWorkspaceBar(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildComposerWorkspaceBarFor(c, p, a.RenderPane)
}

// BuildComposerWorkspaceBarFor 为指定 ChatPane 渲染会话隔离的工作区项目与 Git 状态条。
func BuildComposerWorkspaceBarFor(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a}).buildComposerWorkspaceBarFor(c, p, cp)
}

// GitStatusForCWD 按目标工作目录读取 WorkspaceCache 隔离的 Git 状态快照（不覆盖激活窗格状态）。
func GitStatusForCWD(a *state.App, cwd string) *gitutil.Status {
	return (&view{App: a}).gitStatusForCWD(cwd)
}

// EnsureWorkspaceGitStatusFor 按目标工作目录懒加载 Git 状态到 WorkspaceCache[cwd]，避免双分屏不同项目互相覆写。
func EnsureWorkspaceGitStatusFor(a *state.App, cwd string) {
	(&view{App: a}).ensureWorkspaceGitStatusFor(cwd)
}

// EnsureWorkspaceConfigFor 按目标工作目录懒加载项目配置到 WorkspaceCache[cwd]，避免双分屏不同项目互相覆写。
func EnsureWorkspaceConfigFor(a *state.App, cwd string) {
	(&view{App: a}).ensureWorkspaceConfigFor(cwd)
}

func BuildProjectCreateDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectCreateDialog(c, p)
}

func BuildProjectFoldersDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectFoldersDialog(c, p)
}

func BuildProjectMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectMenu(c, p)
}

func BuildProjectPickerPopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectPickerPopover(c, p)
}

func BuildProjectRemoveDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectRemoveDialog(c, p)
}

func BuildSidebarCarriedPill(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSidebarCarriedPill(c, p)
}

func BuildSidebarProjectGroup(a *state.App, c *ui.Context, keyPrefix string, projIdx int, proj project.Project, sessions []session.Summary, nodes []state.SessionTreeNode, rootIDs []string, now time.Time, p theme.Palette) {
	(&view{App: a}).buildSidebarProjectGroup(c, keyPrefix, projIdx, proj, sessions, nodes, rootIDs, now, p)
}

func CloseProjectWriter(a *state.App) {
	(&view{App: a}).closeProjectWriter()
}

func CreateProject(a *state.App, name string, folders []string) *project.Project {
	return (&view{App: a}).createProject(name, folders)
}

func CurrentScope(a *state.App) workspace.Scope {
	return (&view{App: a}).currentScope()
}

func EffectivePermission(a *state.App) (mode agent.PermissionMode, tightened bool, warnings []string) {
	return (&view{App: a}).effectivePermission()
}

func MoveProject(a *state.App, from, to int) {
	(&view{App: a}).moveProject(from, to)
}

func MoveSessionToProject(a *state.App, sessionID, projectID string) {
	(&view{App: a}).moveSessionToProject(sessionID, projectID)
}

func NewChatInProject(a *state.App, projectID string) {
	(&view{App: a}).newChatInProject(projectID)
}

func OnWorkspaceChanged(a *state.App) {
	(&view{App: a}).onWorkspaceChanged()
}

// LoadBranchesFor 异步加载指定工作区目录的 Git 分支列表并缓存。
func LoadBranchesFor(a *state.App, cwd string) {
	(&view{App: a}).loadBranchesFor(cwd)
}

// SwitchGitBranch 将指定工作区切换到目标 Git 分支并刷新界面状态。
func SwitchGitBranch(a *state.App, cwd, target string) {
	(&view{App: a}).switchGitBranch(cwd, target)
}

// CreateAndSwitchGitBranch 在指定工作区新建并切换到目标 Git 分支。
func CreateAndSwitchGitBranch(a *state.App, cwd, target string) {
	(&view{App: a}).createAndSwitchGitBranch(cwd, target)
}

func OpenProjectCreateDialog(a *state.App) {
	(&view{App: a}).openProjectCreateDialog()
}

func RefreshGitStatusFor(a *state.App, cwd string, force bool) {
	(&view{App: a}).refreshGitStatusFor(cwd, force)
}

func RefreshProjectConfigFor(a *state.App, cwd string) {
	(&view{App: a}).refreshProjectConfigFor(cwd)
}

// EffectiveProjectConfigFor 返回指定工作区目录的有效项目级配置覆写快照。
func EffectiveProjectConfigFor(a *state.App, cwd string) project.ProjectConfig {
	return (&view{App: a}).effectiveProjectConfigFor(cwd)
}

func RemoveProject(a *state.App, projectID string) {
	(&view{App: a}).removeProject(projectID)
}

func RenameProject(a *state.App, projectID, newName string) {
	(&view{App: a}).renameProject(projectID, newName)
}

func ReorderProjectSession(a *state.App, projectID string, currentRootIDs []string, from, to int) {
	(&view{App: a}).reorderProjectSession(projectID, currentRootIDs, from, to)
}

func SaveProjects(a *state.App) {
	(&view{App: a}).saveProjects()
}

func ScopeForSession(a *state.App, sessionID string) workspace.Scope {
	return (&view{App: a}).scopeForSession(sessionID)
}

func SelectWorkspaceProject(a *state.App, projectID string) {
	(&view{App: a}).selectWorkspaceProject(projectID)
}

func SetAllProjectsCollapsed(a *state.App, collapsed bool) {
	(&view{App: a}).setAllProjectsCollapsed(collapsed)
}

func SetGlobalProjectSortMode(a *state.App, mode string) {
	(&view{App: a}).setGlobalProjectSortMode(mode)
}

func WriteProjectsInOrder(a *state.App) {
	(&view{App: a}).writeProjectsInOrder()
}

// FormatGroupedInt 将非负整数按千分位格式化（委托给 internal/ui/atoms/display.FormatGroupedInt）。
func FormatGroupedInt(n int) string {
	if n < 0 {
		n = -n
	}
	return display.FormatGroupedInt(n)
}
