// entry.go 定义 projects 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package projects

import (
	"time"

	"github.com/egoist/mygo/ui"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// Host 定义侧栏项目分组与工作区条所需的最小跨大域回调契约。
type Host struct {
	Sessions *sidebarsess.Host

	BuildSessionTreeNodes             func(c *ui.Context, keyPrefix, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette)
	BuildWorktreeComposerBar          func(c *ui.Context, p theme.Palette, sessionID string)
	SessionHasWorktree                func(sessionID string) bool
	WorktreePickForProject            func(projectID string) bool
	SetWorktreePickForProject         func(projectID string, on bool)
	DisposeSessionView                func(view *state.SessionView)
	InvalidateAutocompleteCaches      func()
	NotifyPopoutWindows               func()
	OpenFilesPanelFor                 func(c *ui.Context, cwd string, extra []string)
	OpenGitPanel                      func(c *ui.Context)
	OpenGitPanelFor                   func(c *ui.Context, cwd string)
	OpenSession                       func(sessionID string)
	ReloadSessions                    func()
	ShowSession                       func(sessionID string)
	SyncOpenPanelsWorkspace           func(force bool)
	SyncSessionModelAndEffortOnSwitch func()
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

func AddFolderToProject(a *state.App, h *Host, projectID, dir string) {
	(&view{App: a, host: h.orEmpty()}).addFolderToProject(projectID, dir)
}

func AddProjectFromDialog(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).addProjectFromDialog()
}

func AddProjectPath(a *state.App, h *Host, dir string) *project.Project {
	return (&view{App: a, host: h.orEmpty()}).addProjectPath(dir)
}

func ArchiveProjectSessions(a *state.App, h *Host, projectID string) {
	(&view{App: a, host: h.orEmpty()}).archiveProjectSessions(projectID)
}

func BuildBranchMenuPopover(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildBranchMenuPopover(c, p)
}

func BuildComposerWorkspaceBar(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildComposerWorkspaceBarFor(c, p, a.Overlays.RenderPane)
}

// BuildComposerWorkspaceBarFor 为指定 ChatPane 渲染会话隔离的工作区项目与 Git 状态条。
func BuildComposerWorkspaceBarFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildComposerWorkspaceBarFor(c, p, cp)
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
func EnsureWorkspaceConfigFor(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).ensureWorkspaceConfigFor(cwd)
}

func BuildProjectCreateDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildProjectCreateDialog(c, p)
}

func BuildProjectFoldersDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildProjectFoldersDialog(c, p)
}

func BuildProjectMenu(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildProjectMenu(c, p)
}

func BuildProjectPickerPopover(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildProjectPickerPopover(c, p)
}

// ToggleProjectPickerFor 切换打开或关闭目标窗格的项目选择器浮层（供顶栏项目面包屑与工作区条共用）。
func ToggleProjectPickerFor(a *state.App, c *ui.Context, cp *state.ChatPane) {
	v := &view{App: a}
	pickerOpen := a.Workspace.ProjectPickerOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
	if pickerOpen {
		v.closeProjectPicker(c)
		return
	}
	v.openProjectPickerFor(c, cp)
}

func BuildProjectRemoveDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildProjectRemoveDialog(c, p)
}

func BuildSidebarCarriedPill(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSidebarCarriedPill(c, p)
}

func BuildSidebarProjectGroup(a *state.App, h *Host, c *ui.Context, keyPrefix string, projIdx int, proj project.Project, sessions []session.Summary, nodes []state.SessionTreeNode, rootIDs []string, now time.Time, p theme.Palette, applyStickyBg func(ui.Element)) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarProjectGroup(c, keyPrefix, projIdx, proj, sessions, nodes, rootIDs, now, p, applyStickyBg)
}

func CreateProject(a *state.App, h *Host, name string, folders []string) *project.Project {
	return (&view{App: a, host: h.orEmpty()}).createProject(name, folders)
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

func MoveSessionToProject(a *state.App, h *Host, sessionID, projectID string) {
	(&view{App: a, host: h.orEmpty()}).moveSessionToProject(sessionID, projectID)
}

// PromoteChatWorkspace 打开目录选择器将散聊临时工作区一键升级为正式项目。
func PromoteChatWorkspace(a *state.App, h *Host, sessionID, chatDir string) {
	(&view{App: a, host: h.orEmpty()}).promoteChatWorkspaceDialog(sessionID, chatDir)
}

// PromoteChatWorkspaceToDir 将散聊临时工作区同步迁移并升级为指定目录的正式项目。
func PromoteChatWorkspaceToDir(a *state.App, h *Host, sessionID, chatDir, targetDir string) (*project.Project, int, error) {
	return (&view{App: a, host: h.orEmpty()}).promoteChatWorkspaceToDir(sessionID, chatDir, targetDir)
}

func NewChatInProject(a *state.App, h *Host, projectID string) {
	(&view{App: a, host: h.orEmpty()}).newChatInProject(projectID)
}

func OnWorkspaceChanged(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).onWorkspaceChanged()
}

// LoadBranchesFor 异步加载指定工作区目录的 Git 分支列表并缓存。
func LoadBranchesFor(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).loadBranchesFor(cwd)
}

// SwitchGitBranch 将指定工作区切换到目标 Git 分支并刷新界面状态。
func SwitchGitBranch(a *state.App, h *Host, cwd, target string) {
	(&view{App: a, host: h.orEmpty()}).switchGitBranch(cwd, target)
}

// CreateAndSwitchGitBranch 在指定工作区新建并切换到目标 Git 分支。
func CreateAndSwitchGitBranch(a *state.App, h *Host, cwd, target string) {
	(&view{App: a, host: h.orEmpty()}).createAndSwitchGitBranch(cwd, target)
}

func OpenProjectCreateDialog(a *state.App) {
	(&view{App: a}).openProjectCreateDialog()
}

func RefreshGitStatusFor(a *state.App, cwd string, force bool) {
	(&view{App: a}).refreshGitStatusFor(cwd, force)
}

func RefreshProjectConfigFor(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).refreshProjectConfigFor(cwd)
}

// EffectiveProjectConfigFor 返回指定工作区目录的有效项目级配置覆写快照。
func EffectiveProjectConfigFor(a *state.App, cwd string) project.ProjectConfig {
	return (&view{App: a}).effectiveProjectConfigFor(cwd)
}

func RemoveProject(a *state.App, h *Host, projectID string) {
	(&view{App: a, host: h.orEmpty()}).removeProject(projectID)
}

func RenameProject(a *state.App, projectID, newName string) {
	(&view{App: a}).renameProject(projectID, newName)
}

func ReorderProjectSession(a *state.App, h *Host, projectID string, currentRootIDs []string, from, to int) {
	(&view{App: a, host: h.orEmpty()}).reorderProjectSession(projectID, currentRootIDs, from, to)
}

func SaveProjects(a *state.App) {
	(&view{App: a}).saveProjects()
}

func ScopeForSession(a *state.App, sessionID string) workspace.Scope {
	return (&view{App: a}).scopeForSession(sessionID)
}

func SelectWorkspaceProject(a *state.App, h *Host, projectID string) {
	(&view{App: a, host: h.orEmpty()}).selectWorkspaceProject(projectID)
}

func SetAllProjectsCollapsed(a *state.App, collapsed bool) {
	(&view{App: a}).setAllProjectsCollapsed(collapsed)
}

func SetGlobalProjectSortMode(a *state.App, mode string) {
	(&view{App: a}).setGlobalProjectSortMode(mode)
}

// FormatGroupedInt 将非负整数按千分位格式化（委托给 internal/ui/atoms/display.FormatGroupedInt）。
func FormatGroupedInt(n int) string {
	if n < 0 {
		n = -n
	}
	return display.FormatGroupedInt(n)
}
