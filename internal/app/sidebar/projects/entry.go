// entry.go 定义 projects 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package projects

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/atoms/display"
)

// Host 定义侧栏项目分组与工作区条所需的最小跨大域回调契约。
type Host struct {
	Sessions       *sidebarsess.Host
	SessionActions statewf.SessionActions
	Worktree       *wt.Coordinator

	BuildWorktreeComposerBar     func(sessionID, paneID, windowID string)
	ApplyWorktreeDiffComments    func(sessionID, text string) error
	IsWorktreeSessionRunning     func(ctx context.Context, sessionID string) bool
	OnWorktreeMutated            func(sessionID string)
	RevealWorktree               func(sessionID string) error
	SessionHasWorktree           func(sessionID string) bool
	WorktreePickForProject       func(projectID string) bool
	SetWorktreePickForProject    func(projectID string, on bool)
	InvalidateAutocompleteCaches func()
	IsPluginEnabled              func(pluginID string) bool
	NotifyPopoutWindows          func()
	OpenFilesPanelFor            func(cwd string, extra []string)
	OpenGitPanel                 func(cwd string)
	SyncOpenPanelsWorkspace      func(force bool)
	OnWorkspaceMutated           func(cwd string, paths ...string)
	OnSessionWorkspaceCommitted  func(sessionID, prevCWD, newCWD string)

	moves map[string]*sessionMove
	state *ViewState
}

// 连续移动共享最后一次确认的归属。过期回包只能更新回滚基准，不能发布界面。
type sessionMove struct {
	generation     uint64
	projectID, cwd string
}

// ClearMutationGens 清理已删除会话在项目宿主中的移动代际记录，拦截删后迟到的移项回包。
func ClearMutationGens(h *Host, ids []string) {
	if h == nil || len(h.moves) == 0 {
		return
	}
	for _, id := range ids {
		delete(h.moves, id)
	}
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// ViewState 返回侧栏项目域私有视图缓存与元素句柄容器，首次访问时懒初始化并复用同一指针。
func (h *Host) ViewState() *ViewState {
	if h == nil {
		return &ViewState{}
	}
	if h.state == nil {
		h.state = &ViewState{}
	}
	return h.state
}

// PreserveRuntimeStateFrom 在壳层重新装配 Host 时保留长生命周期视图状态与会话移项代际记录。
func (h *Host) PreserveRuntimeStateFrom(prev *Host) {
	if h == nil || prev == nil {
		return
	}
	if prev.state != nil {
		h.state = prev.state
	}
	if prev.moves != nil {
		h.moves = prev.moves
	}
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func AddFolderToProject(a *state.App, h *Host, projectID, dir string) {
	newView(a, h).addFolderToProject(projectID, dir)
}

func AddProjectFromDialog(a *state.App, h *Host) {
	newView(a, h).addProjectFromDialog()
}

func AddProjectPath(a *state.App, h *Host, dir string) *project.Project {
	return newView(a, h).addProjectPath(dir)
}

func ArchiveProjectSessions(a *state.App, h *Host, projectID string) {
	newView(a, h).archiveProjectSessions(projectID)
}

// BuildBranchMenuPopover 在主窗口挂载 Git 分支切换弹出菜单。
func BuildBranchMenuPopover(a *state.App, h *Host) {
	BuildBranchMenuPopoverFor(a, h, a.MainWindow())
}

// BuildBranchMenuPopoverFor 在指定窗口作用域挂载 Git 分支切换弹出菜单。
func BuildBranchMenuPopoverFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildBranchMenuPopover(win)
}

func BuildComposerWorkspaceBar(a *state.App, h *Host) {
	var rp *pane.ChatPane
	if win := a.CurrentWindow(); win != nil {
		rp = win.RenderPane
	}
	newView(a, h).buildComposerWorkspaceBarFor(rp)
}

// BuildComposerWorkspaceBarFor 为指定 ChatPane 渲染会话隔离的工作区项目与 Git 状态条。
func BuildComposerWorkspaceBarFor(a *state.App, h *Host, cp *pane.ChatPane) {
	newView(a, h).buildComposerWorkspaceBarFor(cp)
}

func BuildProjectCreateDialog(a *state.App, h *Host) {
	newView(a, h).buildProjectCreateDialog()
}

func BuildProjectFoldersDialog(a *state.App, h *Host) {
	newView(a, h).buildProjectFoldersDialog()
}

func BuildProjectMenu(a *state.App, h *Host) {
	newView(a, h).buildProjectMenu()
}

// BuildProjectPickerPopover 在主窗口挂载工作区项目选择弹出菜单。
func BuildProjectPickerPopover(a *state.App, h *Host) {
	BuildProjectPickerPopoverFor(a, h, a.MainWindow())
}

// BuildProjectPickerPopoverFor 在指定窗口作用域挂载工作区项目选择弹出菜单。
func BuildProjectPickerPopoverFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildProjectPickerPopover(win)
}

// ToggleProjectPickerFor 切换打开或关闭目标窗格的项目选择器浮层（供顶栏项目面包屑与工作区条共用）。
func ToggleProjectPickerFor(a *state.App, cp *pane.ChatPane) {
	v := newView(a, nil)
	win := a.WindowForPane(cp)
	pickerOpen := a.Workspace.ProjectPickerOpen && win != nil &&
		((win.AnchorPaneID == "" && !win.Popout) || cp == nil || win.AnchorPaneID == cp.ID)
	if pickerOpen {
		v.closeProjectPickerFor(win)
		return
	}
	v.openProjectPickerFor(cp)
}

func BuildProjectRemoveDialog(a *state.App, h *Host) {
	newView(a, h).buildProjectRemoveDialog()
}

func BuildSidebarCarriedPill(a *state.App) {
	newView(a, nil).buildSidebarCarriedPill()
}

// ProjectStickyHooks 衔接侧栏两级透明吸顶槽：列表流内登记与注销项目头、容器及动态展开/后续兄弟状态，并在被二级吸顶槽接管时让位隐藏。
type ProjectStickyHooks struct {
	Register   func(projID string, headEl, wrapEl ui.Element, height float32, isOpen, hasNext func() bool)
	Unregister func(projID string, wrapEl ui.Element)
	IsCaptured func(projID string) bool
}

// BuildSidebarProjectGroup 渲染侧栏中单个常驻项目的折叠头、下属会话树与分页翻页行。
func BuildSidebarProjectGroup(
	a *state.App,
	h *Host,
	keyPrefix, projID string,
	sticky ProjectStickyHooks,
	renderTree func(keyPrefix string, limit func() int),
) {
	newView(a, h).buildSidebarProjectGroup(keyPrefix, projID, sticky, renderTree)
}

// BuildSidebarProjectStickyHeader 在侧栏顶层独立透明吸顶槽内渲染当前吸顶项目头，完整复用点击/悬停/新建/菜单交互。
func BuildSidebarProjectStickyHeader(a *state.App, h *Host, keyPrefix, projID string, onToggle func()) {
	v := newView(a, h)
	secKey := statenav.ProjectKeyPrefix + projID
	open := func() bool {
		_ = v.app.SidebarSignals().WatchProjects()
		return !sidebarsess.IsSectionCollapsed(v.app, secKey)
	}
	v.buildProjectHeaderShell(keyPrefix+"sticky-proj-"+projID, secKey, projID, open, false, onToggle)
}

func CreateProject(a *state.App, h *Host, name string, folders []string) *project.Project {
	return newView(a, h).createProject(name, folders)
}

func CurrentScope(a *state.App) workspace.Scope {
	return newView(a, nil).currentScope()
}

// CurrentScopeRoots 返回当前工作区作用域的根目录列表，主工作目录优先并去空、保序去重。
func CurrentScopeRoots(a *state.App) []string {
	scope := CurrentScope(a)
	roots := make([]string, 0, 1+len(scope.ExtraRoots))
	for _, p := range append([]string{scope.CWD}, scope.ExtraRoots...) {
		if p != "" && !slices.Contains(roots, p) {
			roots = append(roots, p)
		}
	}
	return roots
}

func EffectivePermission(a *state.App) (mode agent.PermissionMode, tightened bool, warnings []string) {
	return newView(a, nil).effectivePermission()
}

func MoveProject(a *state.App, from, to int) {
	newView(a, nil).moveProject(from, to)
}

func MoveSessionToProject(a *state.App, h *Host, sessionID, projectID string) {
	newView(a, h).moveSessionToProject(sessionID, projectID)
}

// PromoteChatWorkspace 打开目录选择器将散聊临时工作区一键升级为正式项目。
func PromoteChatWorkspace(a *state.App, h *Host, sessionID, chatDir string) {
	newView(a, h).promoteChatWorkspaceDialog(sessionID, chatDir)
}

// PromoteChatWorkspaceToDir 将散聊临时工作区同步迁移并升级为指定目录的正式项目。
func PromoteChatWorkspaceToDir(a *state.App, h *Host, sessionID, chatDir, targetDir string) (*project.Project, int, error) {
	return newView(a, h).promoteChatWorkspaceToDir(sessionID, chatDir, targetDir)
}

func NewChatInProject(a *state.App, h *Host, projectID string) {
	newView(a, h).newChatInProject(projectID)
}

func OnWorkspaceChanged(a *state.App, h *Host) {
	newView(a, h).onWorkspaceChanged()
}

// LoadBranchesFor 异步加载指定工作区目录的 Git 分支列表并缓存。
func LoadBranchesFor(a *state.App, h *Host, cwd string) {
	newView(a, h).loadBranchesFor(cwd)
}

// SwitchGitBranch 将指定工作区切换到目标 Git 分支并刷新界面状态。
func SwitchGitBranch(a *state.App, h *Host, cwd, target string) {
	newView(a, h).switchGitBranch(cwd, target)
}

// CreateAndSwitchGitBranch 在指定工作区新建并切换到目标 Git 分支。
func CreateAndSwitchGitBranch(a *state.App, h *Host, cwd, target string) {
	newView(a, h).createAndSwitchGitBranch(cwd, target)
}

func OpenProjectCreateDialog(a *state.App) {
	newView(a, nil).openProjectCreateDialog()
}

func RefreshGitStatusFor(a *state.App, cwd string, force bool) {
	newView(a, nil).refreshGitStatusFor(cwd, force)
}

func RefreshProjectConfigFor(a *state.App, h *Host, cwd string) {
	newView(a, h).refreshProjectConfigFor(cwd)
}

// EffectiveProjectConfigFor 返回指定工作区目录的有效项目级配置覆写快照。
func EffectiveProjectConfigFor(a *state.App, cwd string) project.ProjectConfig {
	return newView(a, nil).effectiveProjectConfigFor(cwd)
}

func RemoveProject(a *state.App, h *Host, projectID string) {
	newView(a, h).removeProject(projectID)
}

func RenameProject(a *state.App, projectID, newName string) {
	newView(a, nil).renameProject(projectID, newName)
}

func ReorderProjectSession(a *state.App, h *Host, projectID string, currentRootIDs []string, from, to int) {
	newView(a, h).reorderProjectSession(projectID, currentRootIDs, from, to)
}

func SaveProjects(a *state.App) {
	newView(a, nil).saveProjects()
}

func ScopeForSession(a *state.App, sessionID string) workspace.Scope {
	return newView(a, nil).scopeForSession(sessionID)
}

func SelectWorkspaceProject(a *state.App, h *Host, projectID string) {
	newView(a, h).selectWorkspaceProject(projectID)
}

func SetAllProjectsCollapsed(a *state.App, collapsed bool) {
	newView(a, nil).setAllProjectsCollapsed(collapsed)
}

func SetGlobalProjectSortMode(a *state.App, mode string) {
	newView(a, nil).setGlobalProjectSortMode(mode)
}

// FormatGroupedInt 将非负整数按千分位格式化（委托给 internal/ui/atoms/display.FormatGroupedInt）。
func FormatGroupedInt(n int) string {
	if n < 0 {
		n = -n
	}
	return display.FormatGroupedInt(n)
}
